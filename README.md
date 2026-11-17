# VortexData

Sistema de ingestión y procesamiento concurrente de archivos CSV.

## Levantar el entorno

Desde Ubuntu/WSL2, con Docker Desktop ejecutándose:

```bash
cd ~/projects/VortexData
docker compose up -d --build
```

Verificar servicios:

```bash
docker compose ps
curl http://localhost:3000/health
```

## Crear un job de ingestión

El endpoint recibe el archivo en el campo multipart `file`:

```bash
curl -X POST \
  -F "file=@./archivo.csv" \
  http://localhost:3000/jobs
```

Consultar el estado usando el `id` devuelto:

```bash
curl http://localhost:3000/jobs/<job-id>
```

El `file-processor` reclama jobs `PENDING`, lee el CSV por streaming, valida filas con un worker pool y persiste las filas válidas en lotes mediante `pgx.CopyFrom`.

## Pausar y retomar

```bash
docker compose pause
docker compose unpause
```

Para detener los contenedores sin borrar los volúmenes:

```bash
docker compose stop
docker compose start
```
