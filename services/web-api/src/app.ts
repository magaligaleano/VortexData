import "dotenv/config";
import path from "node:path";
import { mkdir } from "node:fs/promises";
import express from "express";
import multer from "multer";
import { PrismaClient } from "@prisma/client";

const app = express();
const prisma = new PrismaClient();
const port = Number(process.env.PORT ?? 3000);
const uploadsDir = process.env.UPLOADS_DIR ?? "/shared/uploads";

await mkdir(uploadsDir, { recursive: true });
app.use(express.json());

const upload = multer({
  dest: uploadsDir,
  limits: { fileSize: 100 * 1024 * 1024 },
  fileFilter: (_request, file, callback) => {
    const isCsv = path.extname(file.originalname).toLowerCase() === ".csv";
    callback(isCsv ? null : new Error("Only CSV files are supported"), isCsv);
  },
});

app.get("/health", (_request, response) => {
  response.json({ status: "ok", service: "web-api" });
});

app.post("/jobs", upload.single("file"), async (request, response, next) => {
  try {
    if (!request.file) {
      response.status(400).json({ error: "A CSV file is required in the 'file' field" });
      return;
    }

    const job = await prisma.job.create({
      data: {
        originalName: request.file.originalname,
        storagePath: request.file.path,
      },
      select: {
        id: true,
        originalName: true,
        status: true,
        createdAt: true,
      },
    });

    response.status(202).json(job);
  } catch (error) {
    next(error);
  }
});

app.get("/jobs/:id", async (request, response, next) => {
  try {
    const job = await prisma.job.findUnique({
      where: { id: request.params.id },
      select: {
        id: true,
        originalName: true,
        status: true,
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

app.use((error: unknown, _request: express.Request, response: express.Response, _next: express.NextFunction) => {
  const message = error instanceof Error ? error.message : "Unexpected server error";
  response.status(message.startsWith("Only CSV") ? 400 : 500).json({ error: message });
});

app.listen(port, "0.0.0.0", () => {
  console.log(`web-api listening on port ${port}`);
});

const shutdown = async () => {
  await prisma.$disconnect();
};

process.once("SIGINT", shutdown);
process.once("SIGTERM", shutdown);
