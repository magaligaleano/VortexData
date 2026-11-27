FROM node:22-alpine

WORKDIR /app

COPY package*.json ./
RUN npm ci

COPY . .
RUN npx prisma generate
RUN npm run build

EXPOSE 3000
CMD ["sh", "-c", "chown root:10001 /shared/uploads && chmod 2770 /shared/uploads && npx prisma migrate deploy && npm run start"]
