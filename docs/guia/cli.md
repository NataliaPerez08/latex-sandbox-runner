# CLI y comandos

## `latex-sandbox-runner`

Compila un proyecto local.

```text
latex-sandbox-runner -input DIR -output NEW_DIR [-image IMG]
```

| Flag | Por defecto | Descripción |
| --- | --- | --- |
| `-input` | — | Directorio local estable que contiene `main.tex` (obligatorio). |
| `-output` | — | Directorio nuevo de resultados; no debe existir (obligatorio). |
| `-image` | `localhost/latex-sandbox-runner:dev` | Imagen de confianza preconstruida. |

Códigos de salida: `0` éxito, `1` error. Los errores de compilación conservan artefactos y se imprimen en stderr; `Artifacts: <dir>` se imprime en stdout cuando hay TAR válido.

## `latex-api`

Servicio privado de compilación.

```bash
go run ./cmd/latex-api -token-file tokens
```

| Flag | Por defecto | Descripción |
| --- | --- | --- |
| `-addr` | `127.0.0.1:8080` | Dirección de escucha; mantener local/privada. |
| `-jobs` | `jobs` | Directorio de estado y artefactos, por tenant. |
| `-image` | `localhost/latex-sandbox-runner:dev` | Imagen de confianza. |
| `-token-file` | — | Archivo `<token> <tenant> [admin]`, `0600` (obligatorio). |
| `-concurrency` | `2` | Compilaciones en paralelo. |
| `-queue` | `64` | Capacidad de la cola de espera. |
| `-rate` | `60` | Envíos máximos por minuto; `0` = sin límite. |
| `-quota` | `4` | Trabajos activos máximos por tenant; `0` = sin límite. |
| `-retention` | `24h` | Borrar trabajos terminales más antiguos; `0` = desactivado. |
| `-cleanup-interval` | `5m` | Intervalo del barrido de retención. |
| `-storage-budget-mib` | `10240` | Máximo de MiB reservados por directorios de trabajo; `0` = sin límite. |

## `aldine-adapter`

```bash
go run ./cmd/aldine-adapter \
  -addr :4020 \
  -data-dir /ruta/a/aldine/data \
  -api http://127.0.0.1:8080 \
  -api-token-file tokens-worker \
  -auth-file adapter-auth.json
```

| Flag | Por defecto | Descripción |
| --- | --- | --- |
| `-addr` | `:4020` | Escucha (Aldine `COMPILER_URL`). |
| `-data-dir` | — | Volumen de proyectos de Aldine (obligatorio). |
| `-api` | `http://127.0.0.1:8080` | Compile API. |
| `-api-token-file` | `$CREDENTIALS_DIRECTORY/worker-token` | Token de salida hacia la API. |
| `-image` | `localhost/latex-sandbox-runner:dev` | Imagen con `synctex` para lookups. |
| `-auth-file` | `$CREDENTIALS_DIRECTORY/adapter-auth.json` | Registro JSON de tokens entrantes. |

## `overleaf-adapter`

```bash
go run ./cmd/overleaf-adapter \
  -addr :4030 \
  -data-dir /var/lib/overleaf/data \
  -api http://127.0.0.1:8080 \
  -api-token-file tokens-worker \
  -token-file shim-token
```

| Flag | Por defecto | Descripción |
| --- | --- | --- |
| `-addr` | `:4030` | Escucha del shim del CLSI. |
| `-data-dir` | — | Ruta host del volumen de datos del CLSI (obligatoria). |
| `-clsi-prefix` | `/var/lib/overleaf/data` | Ruta del volumen dentro del contenedor. |
| `-api` | `http://127.0.0.1:8080` | Compile API. |
| `-api-token-file` | — | Token hacia la API (obligatorio). |
| `-token-file` | — | Token que debe presentar el shim (obligatorio). |
| `-image` | `localhost/latex-sandbox-runner:dev` | Imagen para lookups de `synctex`/`texcount`. |
| `-max-timeout` | `600s` | Tope para los timeouts de compilación del CLSI. |

## Compilación de documentación

```bash
python3 -m pip install -r requirements-docs.txt
mkdocs serve            # desarrollo
mkdocs build --strict   # sitio estático en site/
./scripts/gen-api-ref.sh  # regenerar docs/api/referencia-go.md (WSL)
```
