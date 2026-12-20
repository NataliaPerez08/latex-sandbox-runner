# Adaptador Aldine (v0.5)

`cmd/aldine-adapter` reemplaza el compiler-service de [Aldine](https://github.com/trahloff/aldine) (fijado en `61c7dd9`, v1.26.0) con el mismo contrato JSON, delegando la compilación en la [Compile API](../api/compile-api.md).

!!! important "Criterio de salida"
    El adaptador monta el volumen de proyectos de Aldine (`-data-dir`), pero los jobs del sandbox solo reciben un upload multipart efímero. **El volumen completo nunca se monta en un trabajo.**

## Contrato

| Ruta | Comportamiento |
| --- | --- |
| `POST /compile` | Valida `projectDir`/`rootFile`, snapshottea el proyecto, sube los archivos, espera el job y publica los artefactos. |
| `POST /stop` | `DELETE` del job en curso; el `/compile` bloqueado responde `stopped:true`. |
| `POST /synctex` | Lookups forward/inverse con el CLI `synctex` en contenedor efímero `--network=none`. |
| `GET /health` | Health check. |
| `GET /catalog` | Catálogo vacío. |
| `POST /format` | `404` ("unavailable"). |

## `/compile` en detalle

- Snapshot de archivos regulares, sin `.git` ni `.aldine-out`, 512 entradas / 32 MiB.
- Upload con rutas relativas más el campo `rootFile`.
- Artefactos publicados en `<dirDelRoot>/.aldine-out/<base>.{pdf,log,synctex.gz}` con paths relativos al proyecto.
- `pdfFresh`/`synctexFresh` reales; log recortado (200 KB cabeza + cola); `errors` parseados de líneas `-file-line-error` y re-relativizados al proyecto.
- `clean` borra `.aldine-out`; `draft` compila completo y responde `needsFullRun:false`.
- `engine` distinto de `pdf` → `400` (solo pdfLaTeX).

## Consistentes con el compiler original

El app-server de Aldine ejecuta `ensureWorktree` + `flushBranchDocs` antes de llamar al compiler; el adaptador captura ese estado en el momento de la petición, más consistente que el compiler original (que leía el directorio durante latexmk). Los resultados se publican solo cuando termina el job, con flags de frescura reales, de modo que el flujo `compileId`/mtime del app-server sigue intacto.

## Auditoría de auxiliares

- **Preamble-cache**: no se delega; compile siempre completo; campo omitido (tolerado).
- **Miniaturas**: `thumbnails:"none"`.
- **`/format`**: `404` ("unavailable").
- **Catálogo**: vacío.

## Cambios en el sandbox

`compile.sh` usa `-f` (corre hasta el final como el compiler de Aldine; exit != 0 si hubo errores) y `-cd` + `ROOT_FILE` (root en subdirectorio, paths relativos al directorio del root). La API acepta subdirectorios en el upload y valida `rootFile` con `runner.ValidRootFile`.

## Validación E2E

MT-14 con el stack completo: app-server con `tsx` + SQLite y `AUTH_ENABLED=1` (sin SMTP, tokens logueados), dos usuarios con ediciones en la misma rama compilando a un PDF común, ramas distintas aisladas por worktree, SyncTeX bidireccional vía app-server, `403` a no-miembros y compiles concurrentes de ambas ramas.
