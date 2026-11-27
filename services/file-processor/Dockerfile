FROM golang:1.24-alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build -o /out/file-processor ./cmd/processor

FROM alpine:3.21

RUN apk add --no-cache wget
RUN addgroup -g 10001 sharedfiles && adduser -D -H -G sharedfiles appuser
WORKDIR /app
COPY --from=builder /out/file-processor /app/file-processor
USER appuser

CMD ["/app/file-processor"]
