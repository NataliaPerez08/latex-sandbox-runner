# LaTeX Sandbox Runner — v1.0.0

CLI en Go sin dependencias externas. Compila un proyecto local estable con `main.tex` usando un contenedor efímero rootless Podman. No es un servicio público ni una certificación de seguridad.

## Requisitos y ejecución en Arch Linux

```bash
sudo pacman -S --needed go podman
podman info --format '{{.Host.Security.Rootless}} {{.Host.CgroupsVersion}}'
# Debe imprimir: true v2
podman build -t localhost/latex-sandbox-runner:dev -f Containerfile .
go test -v ./...
go vet ./...
go build -o latex-sandbox-runner .
./latex-sandbox-runner -input examples/hello -output ./result-hello
ls -l result-hello
```

Ejecutar sin sudo. Si Podman falla, revisar /etc/subuid, /etc/subgid, sesión systemd de usuario y delegación cgroups v2. No desactivar los controles para hacer pasar la prueba. El directorio de resultados debe ser nuevo y estar fuera del proyecto de entrada. La imagen instala TeX Live completo sobre una base Debian bookworm fijada por digest (`Containerfile`); construirla requiere Internet y descarga ~3.9 GB (imagen final ~4.5 GB), compilar no. Los proyectos de ejemplo con varias librerías y el suite funcional están descritos en la sección «Pruebas».

## Diseño

1. Copia local de archivos regulares (32 MiB, 512 entradas, sin .git ni enlaces simbólicos). Se presupone un directorio estable controlado por el operador: no es un snapshot atómico ni un importador de archivos hostiles.
2. Podman rootless local, sin red, sin proxy heredado, sin capabilities, sin escalada, raíz solo lectura, entrada de solo lectura, sin socket de gestión y sin volumen de salida escribible en el host.
3. Compilación pdfLaTeX + latexmk, sin shell escape y sin archivos RC automáticos. El trabajo usa tmpfs de 512 MiB y /tmp de 64 MiB; límite 1 GiB RAM/swap combinado, 1 CPU, 128 procesos, timeout del runtime 300 s, plazo de cliente 315 s (más limpieza; la imagen full tarda ~2 min en montarse en el VM de desarrollo).
4. El contenedor exporta un tar por stdout; Go limita el flujo a 32 MiB y stderr a 1 MiB, permite cuatro nombres fijos de archivos regulares, rechaza rutas y enlaces, y escribe en un nuevo directorio privado. Los PDF, logs y SyncTeX siguen siendo contenido no confiable; no se garantiza que sean seguros para abrir/procesar.
5. Se intenta eliminar el contenedor al finalizar, también al recibir SIGINT/SIGTERM. Un cierre abrupto (SIGKILL) del host/CLI puede dejar recursos huérfanos: falta reconciliación persistente.

El código se separa en `internal/runner` (interfaces `Executor`, `JobStore` y `ArtifactStore`; Podman como primer backend; modelo de trabajo con estados y errores tipados) y la CLI en `main.go`, compatible en flags y códigos de salida.

## Compile API (v0.3–v0.4)

Servidor local/privado (`cmd/latex-api`), solo stdlib, escucha por defecto en 127.0.0.1:8080 y exige token de portador (`-token-file`, 0600, líneas `<token> <tenant>`; un solo campo mapea a `default`). Endpoints: `POST /v1/jobs` (multipart con `main.tex`, `Idempotency-Key` opcional; 202), `GET /v1/jobs/{id}` (estado), `DELETE /v1/jobs/{id}` (cancelación real del contenedor), `GET /v1/jobs/{id}/artifacts/{name}` (solo los 4 nombres permitidos, servidos como adjuntos no confiables), `GET /metrics` (Prometheus: `jobs_total{tenant,state}`, `queue_depth`; requiere token) y `GET /healthz`. Cola acotada y concurrencia global (`-queue`, `-concurrency`), rate limit (`-rate`), cuota por tenant (`-quota`, 429 al exceder jobs activos; contador atómico en memoria — un conteo en disco pierde la carrera contra submits concurrentes), retención (`-retention`, barrido de jobs terminales cada 5 min), estados persistidos en `job.json` por trabajo, idempotencia por clave y tenant, recuperación tras reinicios (jobs no terminales → `failed`) y recolección de contenedores huérfanos al arrancar. Los rechazos tempranos (rate/quota/queue) drenan el body antes de responder para que el cliente reciba el 429/503 limpio en vez de un reset a mitad del upload. Cada token identifica un tenant; los jobs se almacenan en `JobsDir/<tenant>/<id>/` y las operaciones sobre jobs ajenos devuelven 404 (ocultan su existencia). Equidad de cola = tope por tenant, sin round-robin. Los artefactos siguen siendo contenido no confiable; no se reutilizan resultados entre tenants.

El contrato OpenAPI 3.0.3 vive en `internal/api/openapi.yaml`, embebido en el binario y servido en `GET /openapi.yaml`; `GET /docs` abre Swagger UI. Las pruebas de `internal/api/openapi_test.go` fallan si una ruta registrada no aparece en el contrato.

## Aldine Adapter (v0.5)

`cmd/aldine-adapter` reemplaza el compiler-service de [Aldine](https://github.com/trahloff/aldine) (fijado en `61c7dd9`, v1.26.0) con el mismo contrato JSON (`POST /compile`, `/stop`, `/synctex`, `GET /health`, `/catalog`, `POST /format`) pero delegando la compilación en este sandbox vía la Compile API. El adaptador monta el volumen de proyectos de Aldine (`-data-dir`); los jobs del sandbox solo reciben un upload multipart efímero — el volumen completo nunca se monta en un trabajo (criterio de salida v0.5).

- `/compile`: valida `projectDir`/`rootFile` como el compiler original, snapshottea el proyecto (archivos regulares, sin `.git` ni `.aldine-out`, 512 entradas/32 MiB), sube los archivos con sus rutas relativas + campo `rootFile`, espera el job y publica los artefactos en `<dirDelRoot>/.aldine-out/<base>.{pdf,log,synctex.gz}` con paths relativos al proyecto, `pdfFresh`/`synctexFresh` reales, log recortado (200 KB cabeza+cola) y `errors` parseados de las líneas `-file-line-error` re-relativizadas al proyecto. `clean` borra `.aldine-out`; `draft` compila completo y responde `needsFullRun:false`; `engine` distinto de `pdf` → 400 (pdfLaTeX only).
- `/stop`: DELETE del job en curso; el `/compile` bloqueado responde `stopped:true`.
- `/synctex`: lookups forward/inverse ejecutando el CLI `synctex` en un contenedor efífero `--network=none` con la imagen del sandbox (el `.synctex.gz` no confiable nunca se parsea fuera de aislamiento); paths del contenedor (`/work/project/...`) y relativos al compile dir se mapean a paths de proyecto.
- Auxiliares auditados y no delegados: preamble-cache (compile siempre completo, campo omitido — tolerado), miniaturas (`thumbnails:"none"`), `/format` → 404 ("unavailable"), catálogo vacío.

Cambios en el sandbox para la integración: `compile.sh` usa `-f` (corre hasta el final como el compiler de Aldine; exit != 0 si hubo errores) y `-cd` + `ROOT_FILE` (root en subdirectorio, paths relativos al directorio del root); la API acepta subdirectorios en el upload multipart (nombres crudos sanitizados por `cleanName`) y el campo `rootFile` validado por `runner.ValidRootFile`.

Validado E2E con el stack completo de Aldine (MT-14): app-server con `tsx` + SQLite y `AUTH_ENABLED=1` (sin SMTP, tokens logueados), dos usuarios con ediciones en la misma rama compilando a un PDF común, ramas distintas aisladas por worktree, SyncTeX bidireccional vía app-server, 403 a no-miembros y compiles concurrentes de ambas ramas.

## Overleaf CE Adapter (v0.6)

`cmd/overleaf-adapter` reemplaza el sandbox de Server Pro del CLSI de [Overleaf CE](https://github.com/overleaf/overleaf) (monorepo fijado en `e039ad2`) exponiendo el contrato exacto que espera el `DockerRunner.js` del CLSI (open source, sin componentes de Server Pro): `POST /run` (crea el job y responde `{status:"run", token}`), `POST /result` (espera el resultado y lo escribe en el output dir), `DELETE /:token` (cancelación), `GET /healthz`. El CLSI externo corre en podman con `DOCKER_RUNNER=true` y `SANDBOX_ADAPTER_URL` apuntando al adaptador; el `DockerRunner.js` original se monta read-only.

- El CLSI prepara el compile dir como siempre; el adaptador lo snapshottea (archivos regulares, 512 entradas/32 MiB), lo sube multipart a la Compile API con el root derivado del comando latexmk, y copia de vuelta `output.log`, `output.pdf`, `stdout.log` y `synctex.gz` con modo 0644 para que el nginx del CLSI los sirva. `options.timeout` del CLSI (segundos) se traduce al plazo del job; `/stop` del CLSI → DELETE → `terminated`.
- SyncTeX forward/inverse se resuelven con el CLI `synctex` en un contenedor efímero `--network=none` con la imagen del sandbox; los paths del contenedor se mapean a paths de proyecto. Wordcount lo sirve el CLSI nativo.
- Cambios en el sandbox: el tar de resultados ya no viaja por stdout — podman 3.4.4 con `--userns=keep-id` trunca el attach en fronteras de bloque con streams grandes; `compile.sh` escribe el tar a `$RESULT_TAR` (volume efímero `/output`) y el runner lo lee del host con el límite de 32 MiB.

Validado E2E con el stack completo de Overleaf CE (MT-16): mongo 8.0 en replica set + redis + imagen sharelatex oficial en podman rootless, dos usuarios con sesiones reales (alice admin, bob colaborador), proyecto compartido con ediciones de ambos compilando a un PDF común vía el sandbox, PDF servido por el nginx del CLSI, SyncTeX bidireccional y wordcount vía web. Regresión del contrato CLSI en MT-15 (11 casos: básico, errores, subdirectorio, synctex, wordcount, doc de 20000 párrafos, stop, timeout, aislamiento concurrente).

## Compilación incremental (v0.7)

El estado aux de latexmk (`output.aux/fls/fdb_latexmk/toc/...`, nombres fijos por `-jobname=output`) viaja en el tar de resultados con allowlist propia (`runner.Aux`) y el adaptador lo copia de vuelta al compile dir del CLSI, que lo conserva entre compiles como el CLSI nativo. `compile.sh` mueve cualquier `output.*` del input al outdir antes de compilar (con `touch`, porque el `cp` renueva los mtimes de las fuentes). La invalidación es la de latexmk: los checksums de `fdb_latexmk` fuerzan rerun si las fuentes cambiaron; el copyback de aux solo ocurre en compiles con éxito (el fdb de un run fallido hace que latexmk se salte el siguiente). Como el CLSI borra los outputs del build anterior antes de cada compile, el adaptador cachea en memoria el último PDF por compile dir (tope 100 dirs) y lo inyecta en el snapshot: sin eso, cada recompile tibia paga un pase extra por `no_dest`. Los aux son bytes opacos no confiables: solo latexmk los lee dentro del sandbox. Medido E2E vía web (MT-17): frío 2729 ms/3 pases → tibio sin cambios 622 ms/0 pases → con edición 1229 ms/1 pase y PDF correcto.

## Pruebas

Las pruebas unitarias cubren allowlist de resultados, traversal, duplicados, enlaces, copia de entrada sin .git y límite del flujo. Hay un suite funcional reproducible que construye la imagen **full**, verifica librerías con `kpsewhich`/`biber` y compila proyectos reales: `bash scripts/functional-latex-tests.sh` (requiere Podman rootless, Go, `poppler-utils` e Internet para el build; ejecutar en WSL/Linux). Los proyectos `examples/multilib` (amsmath, TikZ/pgfplots, siunitx, listings, biblatex+Biber, babel-spanish, fuentes en subdirectorios), `examples/beamer` y `examples/fonts` (texlive-fonts-extra) cubren la imagen completa; `examples/algorithms` (algorithm+algpseudocode) y `examples/spanish` (UTF-8/babel/csquotes/booktabs) amplían las librerías; el suite genera además un documento de 60 secciones con TOC y referencias cruzadas, prueba dos compilaciones concurrentes con marcadores aislados, valida la allowlist de artefactos y permisos 0700/0600, y ejecuta entradas inválidas (sin `main.tex`, enlace simbólico, 513 entradas, destino existente) más un error TeX. `examples/hello` es la regresión básica. `scripts/functional-compile-api.sh` añade regresiones del contrato de la Compile API (`/healthz`, auth 401, ciclo 202→`succeeded`, 4 artefactos permitidos y cabeceras, rechazo de nombres ajenos, `Idempotency-Key`, error TeX→`failed`, `DELETE`→`cancelled` y `/metrics` con token admin). El job `functional` de CI (`.github/workflows/ci.yml`) ejecuta ambos scripts: prepara subuid/subgid, delega `cpu cpuset io memory pids` al usuario, exige `rootless=true` y cgroups v2 antes de compilar, levanta un `latex-api` efímero para el segundo y adjunta la evidencia como artefacto; no relaja ningún flag de aislamiento del runner. Ejecutar la compilación de ejemplo y comprobar PDF, logs y SyncTeX; repetir con otro directorio de resultados. Probar documentos con error sintáctico (debe terminar con error y conservar logs si hubo un tar válido). Verificar los límites efectivamente aplicados en el runtime con `podman inspect` durante un trabajo y validar limpieza, límites de disco/memoria, timeout y red en una VM de laboratorio dedicada. Verificar compilaciones simultáneas con datos sintéticos separados. Las pruebas de integración MT-01 a MT-10 se ejecutaron el 2026-11-27 en Ubuntu 22.04 con Podman 3.4.4 rootless (evidencias en `MANUAL_TESTS.md`); MT-08 quedó parcial (falta saturación bajo carga y prueba funcional de red) y deben repetirse en la VM de referencia antes de promoción.

## Pendientes / amenaza

- No aceptar usuarios remotos ni documentos hostiles en producción. Rootless Podman comparte kernel; usar VM dedicada para el laboratorio y evaluar runtime reforzado antes de SaaS público. gVisor evaluado (v1.0/v1.2): funciona en podman root (+16% hello, +38% doc grande); rootless ejecuta con podman ≥4.x pero sin límites cgroup aplicables (MT-18g) → la vía endurecida es gVisor en workers root-en-VM. Decisión go/no-go y riesgo residual en `SECURITY.md`.
- Falta snapshot consistente a partir de un editor, garbage collection de imágenes, caché, observabilidad agregada, fijación de imágenes publicadas, revisión de dependencias y pruebas de aislamiento reales. Las E2E de dos usuarios se cerraron en MT-14 (Aldine) y MT-16 (Overleaf CE, contrato CLSI en MT-15).
- La imagen instala **TeX Live completo** (`texlive-full`, más `latexmk`): todas las colecciones, fuentes, idiomas, TikZ/pgfplots, Beamer, Biber, XeLaTeX y LuaLaTeX. `compile.sh` sigue cableando **solo pdfLaTeX** con `main.tex` por defecto; los otros motores no están expuestos aún en el contrato. Las rutas SyncTeX todavía necesitan mapeo para integrar editores.
- No ejecutar código de compilación auxiliar o analizar artefactos del usuario fuera del aislamiento. No reutilizar resultados entre tenants. El runner debe ejecutarse con cuenta dedicada, no con la cuenta que accede a secretos de producción.
- El comportamiento de attach/stdout, flags cgroups, tmpfs y las opciones de latexmk se validaron en ejecución real (MT-05 a MT-08), pero solo con Podman 3.4.4 en Ubuntu; falta la VM de referencia con Arch. El prototipo falla si el resultado no cumple su contrato.

## Documentación del proyecto

- [ROADMAP.md](ROADMAP.md): fases, pendientes y criterios de salida por versión.
- [MANUAL_TESTS.md](MANUAL_TESTS.md): pruebas manuales reproducibles, resultados esperados y registro de evidencias.
- [SECURITY.md](SECURITY.md): modelo de amenazas, riesgo residual y decisión go/no-go.
- [RUNBOOK.md](RUNBOOK.md): operación (despliegue, recuperación, rotación, incidentes); despliegue automatizado en `deploy/` (Ansible + systemd + alertas).

## Licencia

Apache-2.0 (ver [LICENSE](LICENSE)).
