# VortexData

[![CI](https://github.com/magaligaleano/VortexData/actions/workflows/ci.yml/badge.svg)](https://github.com/magaligaleano/VortexData/actions/workflows/ci.yml)

Motor de ingestión y procesamiento concurrente de archivos CSV con arquitectura **dual-engine** (Node.js/TypeScript + Go), inserción masiva mediante PostgreSQL `COPY` y despliegue contenerizado con Docker Compose.

## Arquitectura

VortexData desacopla la capa de API, autenticación y control de estado (**Node.js/TypeScript**) del procesamiento intensivo de archivos (**Go**), coordinándose mediante PostgreSQL y un volumen compartido.

```mermaid
flowchart LR
    Client[Cliente / Web UI] -->|HTTP + JWT| Node[web-api<br/>Node.js + TS + Prisma]
    Node -->|Guarda CSV| Vol[(Volumen Compartido)]
    Node -->|Crea Job PENDING| DB[(PostgreSQL 16)]
    Node -.->|Notifica HTTP interno| Go[file-processor<br/>Go + Worker Pool]
    Go -->|Reclama con SKIP LOCKED| DB
    Go -->|Lee CSV por streaming| Vol
    Go -->|Bulk Insert pgx.CopyFrom| DB
    Go -->|Heartbeat & Limpieza CSV| Vol
```

### Decisiones técnicas clave

* **Arquitectura Dual-Engine (Node.js + Go):** Node.js/TypeScript gestiona autenticación JWT, rate limiting, contratos REST y ORM (Prisma); Go aísla el parseo masivo de CSV con goroutines para no bloquear el *event loop* y mantener un consumo plano de memoria.
* **Concurrencia segura sin broker externo:** El procesador reclama tareas con `SELECT ... FOR UPDATE SKIP LOCKED`, permitiendo escalar múltiples réplicas de `file-processor` sin procesar el mismo job dos veces.
* **Ingesta de alto rendimiento:** Lectura por streaming (`encoding/csv`) + pool de 8 workers concurrentes + inserción por lotes con el protocolo nativo `COPY` de PostgreSQL (`pgx.CopyFrom`).
* **Tolerancia a fallos y limpieza:** Cada job mantiene un *heartbeat* periódico mientras está en `PROCESSING`. Si un worker cae y el job queda inactivo (*stale*) por más de 30 minutos, se recupera automáticamente volviendo a `PENDING` y limpiando registros parciales antes de reprocesarse (los jobs que terminan en `FAILED` no se reintentan automáticamente). Al finalizar —tanto en éxito como en error—, el archivo CSV se elimina del volumen compartido.

### Stack tecnológico

* **API:** Node.js, TypeScript, Express, Prisma ORM, JWT, `express-rate-limit`, OpenAPI 3.
* **Procesador:** Go, `pgx/v5`, Worker Pool concurrente.
* **Infraestructura & CI:** PostgreSQL 16, Docker Compose, GitHub Actions (build, tests unitarios, smoke test end-to-end y verificación de rate limiting).

---

## Levantar el entorno

Requisitos: **Docker** y **Docker Compose**.

1. Cloná el repositorio y creá el archivo de variables de entorno:

```bash
git clone [https://github.com/magaligaleano/VortexData.git](https://github.com/magaligaleano/VortexData.git)
cd VortexData
cp .env.example .env
```

2. Completá `POSTGRES_PASSWORD`, `JWT_SECRET` e `INTERNAL_PROCESSOR_TOKEN` en `.env` con valores aleatorios distintos. Podés generarlos con:

```bash
openssl rand -hex 32
```

3. Construí y levantá los servicios (las migraciones de Prisma se aplican automáticamente al iniciar):

```bash
docker compose up -d --build
```

4. Verificá que los contenedores estén activos:

```bash
docker compose ps
curl http://localhost:3000/health
```

* **Web UI:** `http://localhost:3000`
* **Documentación OpenAPI:** `http://localhost:3000/docs.html`

---

## Uso de la API

### Autenticación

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

Ambos endpoints devuelven un JWT para enviar como `Authorization: Bearer <token>`. Las rutas de autenticación y `POST /jobs` cuentan con rate limiting (**10 solicitudes cada 15 minutos**, devolviendo `429 Too Many Requests`).

### Crear y consultar un job de ingestión

Subir un archivo CSV (máximo **100 MB**, con validación de encabezados y filas) en el campo multipart `file`:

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

---

## Prueba de carga

El repositorio incluye un script de benchmark en PowerShell que crea un usuario temporal, genera un CSV sintético, lo sube a la API y mide el tiempo total de procesamiento:

```powershell
.\scripts\load-test.ps1 -Rows 250000
```

---

## Operaciones útiles

Pausar y retomar contenedores:

```bash
docker compose pause
docker compose unpause
```

Detener los contenedores conservando los volúmenes:

```bash
docker compose stop
docker compose start
```

Reiniciar el entorno desde cero (borrando base de datos y volúmenes):

```bash
docker compose down -v
```