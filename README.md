# VortexData

[![CI](https://github.com/magaligaleano/VortexData/actions/workflows/ci.yml/badge.svg)](https://github.com/magaligaleano/VortexData/actions/workflows/ci.yml)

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

## Autenticación

Registrar un usuario:

```bash
curl -X POST \
  -H "Content-Type: application/json" \
  -d '{"email":"usuario@example.com","password":"una-clave-de-8-caracteres"}' \
  http://localhost:3000/auth/register
```

Iniciar sesión:

```bash
curl -X POST \
  -H "Content-Type: application/json" \
  -d '{"email":"usuario@example.com","password":"una-clave-de-8-caracteres"}' \
  http://localhost:3000/auth/login
```

Ambos endpoints devuelven un JWT. Usalo como `Bearer token` en los endpoints de jobs.

## Crear un job de ingestión

El endpoint recibe el archivo en el campo multipart `file`:

```bash
curl -X POST \
  -H "Authorization: Bearer <token>" \
  -F "file=@./archivo.csv" \
  http://localhost:3000/jobs
```

Consultar el estado usando el `id` devuelto:

```bash
curl -H "Authorization: Bearer <token>" \
  http://localhost:3000/jobs/<job-id>
```

Los jobs llevan un contador de intentos. Los jobs `PROCESSING` sin actividad durante 30 minutos vuelven a `PENDING` para recuperarse, y cada reintento elimina los registros parciales anteriores antes de procesar nuevamente.

El `file-processor` reclama jobs `PENDING`, lee el CSV por streaming, valida filas con un worker pool y persiste las filas válidas en lotes mediante `pgx.CopyFrom`.

## Prueba de carga

Desde PowerShell en Windows:

```powershell
.\scripts\load-test.ps1 -Rows 250000
```

El script crea un usuario temporal, genera un CSV, lo sube a la API y espera hasta 10 minutos a que el job finalice. Reporta tiempos y conteos de filas.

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
