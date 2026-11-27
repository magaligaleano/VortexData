import "dotenv/config";
import path from "node:path";
import { mkdir } from "node:fs/promises";
import express, { type NextFunction, type Request, type Response } from "express";
import { rateLimit } from "express-rate-limit";
import multer from "multer";
import bcrypt from "bcryptjs";
import jwt from "jsonwebtoken";
import { PrismaClient } from "@prisma/client";
import { startJobProcessing } from "./services/goClient.js";

const app = express();
const prisma = new PrismaClient();
const port = Number(process.env.PORT ?? 3000);
const uploadsDir = process.env.UPLOADS_DIR ?? "/shared/uploads";
const jwtSecret = process.env.JWT_SECRET;
const authRateLimit = rateLimit({
  windowMs: 15 * 60 * 1000,
  limit: 10,
  standardHeaders: true,
  legacyHeaders: false,
  handler: (_request, response) => {
    response.status(429).json({ error: "Too many requests, please try again later." });
  },
});
const jobCreationRateLimit = rateLimit({
  windowMs: 15 * 60 * 1000,
  limit: 10,
  standardHeaders: true,
  legacyHeaders: false,
  handler: (_request, response) => {
    response.status(429).json({ error: "Too many requests, please try again later." });
  },
});

if (!jwtSecret) {
  throw new Error("JWT_SECRET is required");
}

await mkdir(uploadsDir, { recursive: true });
app.use(express.json());
app.use(express.static(path.join(process.cwd(), "public")));

type AuthenticatedRequest = Request & { userId?: string };

const authenticate = (request: AuthenticatedRequest, response: Response, next: NextFunction) => {
  const header = request.header("authorization");
  const token = header?.startsWith("Bearer ") ? header.slice("Bearer ".length) : undefined;

  if (!token) {
    response.status(401).json({ error: "Authorization bearer token is required" });
    return;
  }

  try {
    const payload = jwt.verify(token, jwtSecret);
    if (typeof payload !== "object" || typeof payload.sub !== "string") {
      response.status(401).json({ error: "Invalid authentication token" });
      return;
    }
    request.userId = payload.sub;
    next();
  } catch {
    response.status(401).json({ error: "Invalid or expired authentication token" });
  }
};

const upload = multer({
  dest: uploadsDir,
  limits: { fileSize: 100 * 1024 * 1024 },
  fileFilter: (_request, file, callback) => {
    const isCsv = path.extname(file.originalname).toLowerCase() === ".csv";
    if (!isCsv) {
      callback(new Error("Only CSV files are supported"));
      return;
    }
    callback(null, true);
  },
});

app.get("/health", (_request, response) => {
  response.json({ status: "ok", service: "web-api" });
});

app.get("/docs", (_request, response) => {
  response.sendFile(path.join(process.cwd(), "public", "docs.html"));
});

app.post("/auth/register", authRateLimit, async (request, response, next) => {
  try {
    const email = normalizeEmail(request.body?.email);
    const password = request.body?.password;

    if (!email || typeof password !== "string" || password.length < 8) {
      response.status(400).json({ error: "A valid email and a password of at least 8 characters are required" });
      return;
    }

    const passwordHash = await bcrypt.hash(password, 12);
    const user = await prisma.user.create({
      data: { email, passwordHash },
      select: { id: true, email: true, createdAt: true },
    });

    response.status(201).json({ user, token: createToken(user.id) });
  } catch (error) {
    if (isUniqueConstraintError(error)) {
      response.status(409).json({ error: "Email is already registered" });
      return;
    }
    next(error);
  }
});

app.post("/auth/login", authRateLimit, async (request, response, next) => {
  try {
    const email = normalizeEmail(request.body?.email);
    const password = request.body?.password;
    const user = email ? await prisma.user.findUnique({ where: { email } }) : null;

    if (!user || typeof password !== "string" || !(await bcrypt.compare(password, user.passwordHash))) {
      response.status(401).json({ error: "Invalid email or password" });
      return;
    }

    response.json({
      user: { id: user.id, email: user.email, createdAt: user.createdAt },
      token: createToken(user.id),
    });
  } catch (error) {
    next(error);
  }
});

app.post("/jobs", jobCreationRateLimit, authenticate, upload.single("file"), async (request: AuthenticatedRequest, response, next) => {
  try {
    if (!request.file || !request.userId) {
      response.status(400).json({ error: "A CSV file is required in the 'file' field" });
      return;
    }

    const job = await prisma.job.create({
      data: {
        originalName: request.file.originalname,
        storagePath: request.file.path,
        ownerId: request.userId,
      },
      select: {
        id: true,
        originalName: true,
        status: true,
        createdAt: true,
      },
    });

    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), 10_000);
    void startJobProcessing(
      { jobId: job.id, storagePath: request.file.path },
      controller.signal,
    ).finally(() => clearTimeout(timeout)).catch(async (error) => {
      console.error(`Could not notify file-processor for job ${job.id}:`, error);
    });

    response.status(202).json(job);
  } catch (error) {
    next(error);
  }
});

app.get("/jobs", authenticate, async (request: AuthenticatedRequest, response, next) => {
  try {
    const jobs = await prisma.job.findMany({
      where: { ownerId: request.userId },
      orderBy: { createdAt: "desc" },
      select: {
        id: true,
        originalName: true,
        status: true,
        attemptCount: true,
        totalRows: true,
        validRows: true,
        invalidRows: true,
        errorMessage: true,
        createdAt: true,
        updatedAt: true,
      },
    });
    response.json(jobs);
  } catch (error) {
    next(error);
  }
});

app.get("/jobs/:id", authenticate, async (request: AuthenticatedRequest, response, next) => {
  try {
    const jobId = request.params.id;
    if (typeof jobId !== "string" || !isUuid(jobId)) {
      response.status(400).json({ error: "Invalid job id" });
      return;
    }

    const job = await prisma.job.findFirst({
      where: { id: jobId, ownerId: request.userId },
      select: {
        id: true,
        originalName: true,
        status: true,
        attemptCount: true,
        totalRows: true,
        validRows: true,
        invalidRows: true,
        errorMessage: true,
        createdAt: true,
        updatedAt: true,
      },
    });

    if (!job) {
      response.status(404).json({ error: "Job not found" });
      return;
    }

    response.json(job);
  } catch (error) {
    next(error);
  }
});

app.use((error: unknown, _request: Request, response: Response, _next: NextFunction) => {
  const message = error instanceof Error ? error.message : "Unexpected server error";
  response.status(message.startsWith("Only CSV") ? 400 : 500).json({ error: message });
});

const server = app.listen(port, "0.0.0.0", () => {
  console.log(`web-api listening on port ${port}`);
});

const shutdown = async () => {
  server.close();
  await prisma.$disconnect();
};

process.once("SIGINT", shutdown);
process.once("SIGTERM", shutdown);

function normalizeEmail(value: unknown): string | null {
  if (typeof value !== "string") {
    return null;
  }
  const email = value.trim().toLowerCase();
  return /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email) ? email : null;
}

function createToken(userId: string): string {
  return jwt.sign({}, jwtSecret as string, { subject: userId, expiresIn: "8h" });
}

function isUniqueConstraintError(error: unknown): boolean {
  return typeof error === "object" && error !== null && "code" in error && error.code === "P2002";
}

function isUuid(value: string): boolean {
  return /^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i.test(value);
}
