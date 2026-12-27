# Compile API

Servicio HTTP local/privado, solo stdlib, expuesto por `cmd/latex-api`. Escucha por defecto en `127.0.0.1:8080`. Cada bearer token mapea a un tenant y toda operación se autoriza contra él. Los artefactos son contenido no confiable y **nunca** se sirven en línea.

## Endpoints

| Método | Ruta | Descripción |
| --- | --- | --- |
| `POST` | `/v1/jobs` | Crea un job (multipart). Responde `202` con el identificador. |
| `GET` | `/v1/jobs/{id}` | Estado del job. |
| `DELETE` | `/v1/jobs/{id}` | Cancelación real del contenedor. |
| `GET` | `/v1/jobs/{id}/artifacts/{name}` | Descarga un artefacto como adjunto. |
| `GET` | `/metrics` | Métricas Prometheus (solo token `admin`). |
| `GET` | `/healthz` | Health check sin autenticación. |
| `GET` | `/openapi.yaml` | Contrato OpenAPI 3.0.3 embebido (público). |
| `GET` | `/docs` | Swagger UI sobre `/openapi.yaml`. |

## Autenticación

El archivo dado por `-token-file` debe ser `0600` y contener una línea por token:

```text
token-de-worker   alpha
otro-token        beta
token-de-admin    ops   admin
```

- Una sola campo mapea al tenant `default`.
- Dos campos: `<token> <tenant>`.
- Tres campos: `<token> <tenant> admin` habilita `/metrics`.
- Los nombres de tenant solo admiten `[a-z0-9-]`, longitud ≤ 63.
- Jobs ajenos devuelven `404` para no revelar su existencia.

## Envío de un job

`POST /v1/jobs` usa `multipart/form-data`:

- Archivos con sus rutas relativas (los nombres crudos se sanitizan con `cleanName`; se aceptan subdirectorios).
- Campo `rootFile` opcional, validado por `runner.ValidRootFile` cuando el root está en un subdirectorio.
- Cabecera `Idempotency-Key` opcional: la clave se scope por tenant.

Límites: 32 MiB de archivos, 40 MiB de body, 512 entradas. Los rechazos tempranos por rate/quota/cola drenan el body antes de responder, para que el cliente reciba un `429`/`503` limpio y no un reset a mitad del upload.

```bash
curl -X POST http://127.0.0.1:8080/v1/jobs \
  -H 'Authorization: Bearer token-de-worker' \
  -H 'Idempotency-Key: rev-123' \
  -F 'main.tex=@examples/hello/main.tex' \
  -F 'rootFile=main.tex'
```

## Estados

`queued` → `preparing` → `running` → `succeeded` | `failed` | `timed_out` | `cancelled`.

`ErrCompileFailed` puede llevar un TAR válido: los artefactos se almacenan igualmente para diagnóstico. `job.json` persiste el estado por trabajo; tras un reinicio los jobs no terminales pasan a `failed` y se recogen contenedores huérfanos.

## Nombres de artefactos

La allowlist es estricta y solo permite archivos regulares:

| Nombre | Contenido |
| --- | --- |
| `output.pdf` | PDF generado. |
| `output.log` | Log de latexmk. |
| `output.synctex.gz` | SyncTeX. |
| `output.aux` y el resto de `output.*` | Estado auxiliar de latexmk (incremental). |

Cualquier ruta con separadores, `..` o enlaces se rechaza; los archivos se entregan como `attachment` y el cliente debe tratarlos como no confiables.

## Admisión y equidad

- `-concurrency`: compilaciones paralelas globales.
- `-queue`: capacidad de espera; `503` si está llena.
- `-rate`: envíos por minuto; `429` al exceder.
- `-quota`: trabajos activos por tenant, contador **atómico en memoria** (un conteo en disco pierde la carrera contra submits concurrentes).
- `-storage-budget-mib`: tope de bytes reservados por directorios de trabajo.
- Equidad: tope por tenant, sin round-robin.

## Health y métricas

`GET /healthz` es público. `GET /metrics` exige bearer token con rol `admin` (tercer campo del archivo de tokens); otros tokens reciben `403`. Series Prometheus:

```text
jobs_total{tenant,state}
queue_depth
```

No incluyen datos privados de documentos.

## OpenAPI y Swagger UI

El contrato de la API es un documento **OpenAPI 3.0.3** versionado en `internal/api/openapi.yaml`, embebido en el binario:

| Ruta | Contenido |
| --- | --- |
| `GET /openapi.yaml` | La especificación completa (`application/yaml`), pública como `/healthz`: solo expone el contrato, nunca datos de tenants. |
| `GET /docs` | Swagger UI con el botón *Try it out* habilitado; carga la especificación desde `/openapi.yaml`. |

Los recursos de la UI (swagger-ui-dist `5.36.0`) vienen de un CDN fijado por versión: el navegador necesita Internet para renderizarla, pero `/openapi.yaml` queda disponible sin conexión para herramientas (generación de clientes, linters, Postman, Insomnia).

```bash
# Validar el contrato
python -m openapi_spec_validator internal/api/openapi.yaml

# Abrir la UI con el servicio en marcha
xdg-open http://127.0.0.1:8080/docs
```

Las pruebas de `internal/api/openapi_test.go` verifican que la especificación se sirve y que **toda ruta registrada en el servidor aparece en el documento** (guarda contra desfases entre código y contrato).

## Referencia de código

La [referencia Go generada](referencia-go.md) se produce desde los comentarios de godoc con `scripts/gen-api-ref.sh`.
