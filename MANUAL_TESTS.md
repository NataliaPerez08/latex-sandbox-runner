# Manual de pruebas — v0.1

Plan reproducible para Linux (Arch como referencia). Todas las pruebas de integración están **pendientes de ejecución**. Los resultados esperados son criterios de aceptación, no resultados observados. Usar una VM dedicada, cuenta sin privilegios y datos sintéticos. No usar documentos de clientes ni secretos reales.

## 0. Preparación

Desde la raíz del proyecto, en Bash, sin `sudo` excepto para instalar paquetes:

```bash
sudo pacman -S --needed go podman poppler
podman info --format '{{.Host.Security.Rootless}} {{.Host.CgroupsVersion}}'
podman --version
go version
uname -r
podman build -t localhost/latex-sandbox-runner:dev -f Containerfile .
go test -v ./...
go vet ./...
sh -n compile.sh
go build -o latex-sandbox-runner .
LAB=$(mktemp -d "${TMPDIR:-/tmp}/lsr-tests.XXXXXXXX")
mkdir -p "$LAB/evidence"
printf 'Laboratorio: %s\n' "$LAB"
```

Esperado: `true v2`, imagen y binario construidos, pruebas y análisis estático correctos. Conservar versión de Podman, kernel, Go, ID de imagen (`podman image inspect localhost/latex-sandbox-runner:dev`) y commit si existe. Los directorios de resultados deben ser nuevos y externos al proyecto de entrada. Ejecutar los bloques en la misma sesión; para repetir una prueba, elegir otro directorio de salida o crear un LAB nuevo. No desactivar restricciones si algo falla.

## MT-01 — Compilación básica y artefactos (obligatoria)

```bash
./latex-sandbox-runner -input examples/hello -output "$LAB/hello"
ls -l "$LAB/hello"
pdfinfo "$LAB/hello/output.pdf"
pdftotext "$LAB/hello/output.pdf" -
gzip -t "$LAB/hello/output.synctex.gz"
test -s "$LAB/hello/compile.log"
```

Esperado: código 0; PDF legible, texto correspondiente al ejemplo, `output.log`, `compile.log` y SyncTeX válido. Solo deben existir los cuatro nombres permitidos. La validación de PDF no implica que cualquier PDF sea seguro; usar herramientas únicamente sobre el ejemplo controlado.

## MT-02 — Error de sintaxis (obligatoria)

```bash
mkdir "$LAB/bad"
cat > "$LAB/bad/main.tex" <<'TEX'
\documentclass{article}
\begin{document}
\ComandoInexistenteDePrueba
\end{document}
TEX
./latex-sandbox-runner -input "$LAB/bad" -output "$LAB/bad-out"
rc=$?; printf 'exit=%s\n' "$rc"
ls -l "$LAB/bad-out"
```

Esperado: código distinto de 0 y `compile.log` si el contenedor devolvió un TAR válido. El log debe explicar el error TeX. No tratar un PDF parcial como éxito.

## MT-03 — Validación de entradas y destinos (obligatoria)

```bash
mkdir "$LAB/no-main" "$LAB/link" "$LAB/large" "$LAB/many"
cp examples/hello/main.tex "$LAB/link/"
ln -s main.tex "$LAB/link/alias.tex"
cp examples/hello/main.tex "$LAB/large/"
truncate -s 33M "$LAB/large/extra.bin"
cp examples/hello/main.tex "$LAB/many/"
for i in $(seq 1 512); do touch "$LAB/many/f-$i"; done
for case in no-main link large many; do
  ./latex-sandbox-runner -input "$LAB/$case" -output "$LAB/$case-out"
  printf '%s exit=%s\n' "$case" "$?"
done
./latex-sandbox-runner -input examples/hello -output "$LAB/hello"
printf 'existing output exit=%s\n' "$?"
```

Esperado: todos los casos fallan antes de compilar: falta `main.tex`, enlace simbólico, más de 32 MiB, más de 512 entradas, destino existente. El resultado de MT-01 no debe sobrescribirse. La exclusión de `.git` y la validación de TAR se cubren también en `go test -v ./...`.

## MT-04 — Dos trabajos concurrentes (obligatoria)

```bash
for tenant in A B; do
  mkdir "$LAB/project-$tenant"
  cat > "$LAB/project-$tenant/main.tex" <<TEX
\\documentclass{article}
\\begin{document}
Tenant-$tenant-SYNTHETIC
\\end{document}
TEX
done
./latex-sandbox-runner -input "$LAB/project-A" -output "$LAB/out-A" > "$LAB/evidence/A.log" 2>&1 &
a=$!
./latex-sandbox-runner -input "$LAB/project-B" -output "$LAB/out-B" > "$LAB/evidence/B.log" 2>&1 &
b=$!
wait "$a"; ra=$?
wait "$b"; rb=$?
printf 'A=%s B=%s\n' "$ra" "$rb"
pdftotext "$LAB/out-A/output.pdf" "$LAB/evidence/A.txt"
pdftotext "$LAB/out-B/output.pdf" "$LAB/evidence/B.txt"
cat "$LAB/evidence/"{A,B}.txt
```

Esperado: ambos códigos 0, cada PDF contiene exclusivamente su marcador y no el del otro. Esto comprueba separación funcional de resultados, no demuestra por sí solo una frontera de seguridad.

## MT-05 — Timeout y limpieza (obligatoria)

Documento sintético que no termina; ejecutar solo en la VM. El timeout configurado es 120 s para el runtime y 135 s para el cliente, más limpieza acotada; el tiempo observado puede variar por preparación y entorno.

```bash
mkdir "$LAB/slow"
cat > "$LAB/slow/main.tex" <<'TEX'
\documentclass{article}
\begin{document}
\loop\iftrue\repeat
\end{document}
TEX
time ./latex-sandbox-runner -input "$LAB/slow" -output "$LAB/slow-out"
printf 'exit=%s\n' "$?"
podman ps -a --filter name=latex-job-
```

Esperado: fallo acotado (si TeX falla antes del timeout, repetir con una fixture controlada que permanezca activa), ningún contenedor de esta prueba residual, y el host continúa disponible. No se exige un TAR válido al matar un trabajo. Si queda un contenedor, registrar ID y revisar antes de eliminarlo con `podman rm -f ID` (solo el ID propio de la prueba).

## MT-06 — Inspección del aislamiento efectivo (obligatoria)

Mientras MT-05 esté activo, desde otra terminal de la misma cuenta:

```bash
podman ps --filter name=latex-job- --format '{{.ID}} {{.Names}}'
# Seleccionar el ID del trabajo de prueba, no uno ajeno:
read -r -p 'ID del contenedor: ' CID
podman inspect "$CID"
podman stats --no-stream "$CID"
podman exec "$CID" sh -c 'id; cat /proc/self/status; cat /proc/self/mountinfo; cat /proc/net/route'
podman exec "$CID" sh -c 'for f in cpu.max memory.max memory.swap.max pids.max; do printf "%s: " "$f"; cat "/sys/fs/cgroup/$f"; done'
```

Revisar los valores efectivos: usuario no root, `CapEff` cero, `NoNewPrivs: 1`, red none sin ruta externa, raíz e `/input` solo lectura, `/work` y `/tmp` temporales, sin socket de gestión ni volumen general de proyectos. CPU equivalente a un core, memoria 1 GiB, swap adicional cero, 128 procesos. Los límites pueden aparecer en cgroups ancestros; si no son visibles, comprobar desde el host y marcar inconcluso hasta confirmarlos. Guardar evidencias redactadas si incluyen rutas personales. `podman stats` por sí solo no demuestra límites ni aislamiento de red.

## MT-07 — Acceso a archivos y escritura (obligatoria)

Durante un trabajo activo de MT-05, desde la terminal de inspección:

```bash
podman exec "$CID" sh -c 'ls -la /input; test ! -e /run/podman/podman.sock && test ! -e /var/run/docker.sock'
podman exec "$CID" sh -c 'touch /input/probe'; echo "input write exit=$?"
podman exec "$CID" sh -c 'touch /etc/lsr-probe'; echo "root write exit=$?"
podman exec "$CID" sh -c 'touch /work/probe && rm /work/probe'
```

Esperado: `/input` solo contiene la copia de la fixture; no hay sockets de gestión; escribir en `/input` o raíz falla; `/work` permite escritura. Inspeccionar mounts para confirmar que ningún directorio de otros proyectos o del host se expone. Repetir con dos trabajos activos y verificar que las entradas visibles pertenecen a cada trabajo. No usar secretos reales como marcadores.

## MT-08 — Red y límites de recursos (obligatoria)

Con trabajo activo, verificar `podman inspect`, `/proc/net/route`, `podman stats` y cgroups como en MT-06. Si se dispone de herramientas diagnósticas en una imagen de laboratorio confiable, comprobar conexión a un servidor de prueba propio de la VM: debe fallar desde el sandbox (no usar servicios externos). Verificar el tamaño efectivo de tmpfs:

```bash
podman exec "$CID" df -k /work /tmp
```

Esperado: `/work` de 512 MiB, `/tmp` de 64 MiB, red externa inaccesible. Para una prueba funcional de saturación de disco, CPU, memoria y procesos, usar fixtures acotadas en una VM y monitorizar el host; comprobar que el trabajo que alcanza su límite falla sin afectar otro trabajo ni el host. No ejecutar cargas ilimitadas fuera del sandbox. Registrar cada recurso por separado; si solo se verificó configuración y no comportamiento bajo carga, marcar la prueba parcial/pendiente.

## MT-09 — Limpieza y recuperación (obligatoria)

Tras MT-01, MT-02, MT-04 y MT-05:

```bash
podman ps -a --filter name=latex-job-
find "${TMPDIR:-/tmp}" -maxdepth 1 -user "$(id -u)" -name 'latex-job-*' -print
```

Comparar con el inventario previo; no deben quedar recursos nuevos de trabajos finalizados normalmente. Una interrupción abrupta de CLI/host puede dejar directorios o contenedores huérfanos: limitación conocida; probar recuperación solo en VM y registrar los recursos, sin eliminar los de otros trabajos. Reconciliación automática pendiente para v0.3. La v0.1 no tiene cancelación explícita por API.

## MT-10 — Artefactos y regresiones (obligatoria)

```bash
go test -v ./...
go vet ./...
sh -n compile.sh
```

Esperado: `TestArtifacts`, `TestLinkArtifact`, `TestSnapshot`, `TestBounded` pasan. Revisar permisos de salidas (directorio 0700 y archivos 0600), allowlist y ausencia de archivos inesperados. La prueba unitaria de TAR no certifica seguridad de los PDF o logs.

## Registro de resultados

Estados: PASS / FAIL / BLOCKED / NOT RUN. No declarar PASS sin evidencia. Repetir después de cambios de imagen, runtime o código.

| ID | Estado inicial | Evidencia / observaciones |
| --- | --- | --- |
| MT-01 | PASS | 2026-11-27, Ubuntu 22.04 (kernel 5.15.0-203), Podman 3.4.4 rootless (cgroups v2, sesión systemd con delegación `cpu io memory pids`), usuario sin privilegios `latex`, imagen `ffd2fdb7e641`, binario Go 1.23. Exit 0; solo los 4 nombres permitidos; permisos dir 0700 / archivos 0600; PDF `%PDF-1.5` (pdfTeX-1.40.24) legible con pdfinfo/pdftotext (texto del ejemplo correcto); `gzip -t` SyncTeX OK; `compile.log` (1593 B) y `output.log` (2740 B) no vacíos; sin contenedores residuales. Hallazgo corregido: `podman info --format` usaba un campo de plantilla inexistente (`CgroupsVersion`); sustituido por parse JSON de `cgroupVersion`/`security.rootless` (main.go). Nota: Podman 3.4.4 ≠ versión de referencia Arch; repetir en VM dedicada según manual. |
| MT-02 | PASS | Exit 1 con "compilation failed: exit status 12"; artefactos escritos (`compile.log`, `output.log`), sin PDF. `compile.log` explica el error TeX: `./main.tex:3: Undefined control sequence. l.3 \ComandoInexistenteDePrueba`. Sin PDF parcial tratado como éxito. |
| MT-03 | PASS | 5/5 casos rechazados antes de compilar: sin `main.tex` (lstat), enlace simbólico ("non-regular input"), >32 MiB ("input size limit exceeded"), >512 entradas ("too many input entries"), destino existente ("output path must not exist"). Salida de MT-01 intacta (timestamp y contenido sin cambios); sin directorios de salida residuales de los casos rechazados. |
| MT-04 | PASS | Dos trabajos en paralelo: A=0 B=0. `pdftotext` de cada PDF contiene exclusivamente su marcador (`Tenant-A-SYNTHETIC` / `Tenant-B-SYNTHETIC`), sin contaminación cruzada (evidence/A.txt, B.txt). Separación funcional, no frontera de seguridad. |
| MT-05 | PASS | Fallo acotado en 123 s (timeout runtime 120 s + limpieza; dentro del plazo cliente de 135 s). CLI: "runtime failed: exit status 255" (kill por `--timeout`). Sin TAR válido, permitido al matar el trabajo. Host disponible tras la prueba. |
| MT-06 | PASS | `podman exec` con trabajo activo: uid=1005 (no root), `CapEff: 0000000000000000`, `NoNewPrivs: 1`, `/proc/net/route` sin rutas. Cgroups efectivos leídos dentro del contenedor: `cpu.max 100000 100000` (1 CPU), `memory.max 1073741824` (1 GiB), `memory.swap.max 0`, `pids.max 128`. Montajes: `/` y `/input` ro, `/work` y `/tmp` tmpfs rw,nosuid,nodev,noexec. `podman stats`: límite 1.074 GB visible, NET IO `--`. Sin socket de gestión ni volumen general (evidence/mt06-*). |
| MT-07 | PASS | `/input` contiene solo `main.tex` de la fixture; `podman.sock`/`docker.sock` ausentes; escritura en `/input` falla (exit 1); escritura en `/etc` falla (exit 1); `/work` permite escritura y borrado (exit 0). |
| MT-08 | PARTIAL | tmpfs efectivos verificados con `df -k`: `/work` 524288 KiB (512 MiB), `/tmp` 65536 KiB (64 MiB). Red: sin rutas en `/proc/net/route` (verificación de configuración). Faltan: prueba funcional de conexión contra servidor propio de la VM y saturación de disco/CPU/memoria/procesos bajo carga → repetir en VM dedicada y promover a PASS. |
| MT-09 | PASS | Tras MT-01/02/04/05: `podman ps -a --filter name=latex-job-` vacío; sin directorios `/tmp/latex-job-*` del usuario; `slow-out` no creado (trabajo matado sin TAR válido). Sin recursos huérfanos de trabajos con finalización normal. |
| MT-10 | PASS | `TestArtifacts`, `TestLinkArtifact`, `TestSnapshot`, `TestBounded` PASS; `go vet` OK; `sh -n compile.sh` OK. Permisos verificados: directorios 0700, archivos 0600; solo los 4 nombres permitidos en todas las salidas. |

Fecha, operador, versión/commit, kernel, Podman, imagen ID, tiempo de ejecución, código de salida y evidencia por caso. Un fallo de aislamiento, límites efectivos o limpieza normal bloquea la promoción. Los cierres abruptos son una limitación explícita, no una prueba superada de recuperación. Consultar `README.md` y `ROADMAP.md` antes de iniciar la siguiente fase.

## Registro de re-ejecución — v0.2 (Runtime Abstraction)

2026-11-27, mismo entorno que la ejecución v0.1 (Ubuntu 22.04, kernel 5.15.0-203, Podman 3.4.4 rootless con delegación `cpu io memory pids`, usuario `latex`, Go 1.23). Imagen reconstruida con base fijada por digest `debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e` (ID `ffd2fdb7e641`, reproducible); versiones apt en `evidence/apt-versions.txt`. CLI refactorizada en `internal/runner` (interfaces `Executor`/`JobStore`/`ArtifactStore`, errores tipados, `signal.NotifyContext`); flags y códigos de salida sin cambios.

| ID | Estado | Observaciones |
| --- | --- | --- |
| MT-01 | PASS | Exit 0; 4 artefactos, permisos 0700/0600, PDF legible con texto del ejemplo, SyncTeX gzip válido, logs no vacíos. |
| MT-02 | PASS | Exit 1; `compilation failed: exit status 12 (see compile.log)`; error TeX en log; sin PDF. |
| MT-03 | PASS | 5/5 rechazados antes de compilar con errores tipados (`main.tex missing or not regular`, `non-regular input`, `input size limit exceeded`, `too many input entries`, `output path must not exist`); salida de MT-01 intacta. |
| MT-04 | PASS | A=0 B=0 en paralelo; marcadores exclusivos por PDF. |
| MT-05 | PASS | Fallo acotado 124 s; `runtime failed: exit status 255`; sin TAR válido (permitido); host disponible. |
| MT-06 | PASS | uid=1005, CapEff=0, NoNewPrivs=1, sin rutas; cgroups efectivos: 1 CPU / 1 GiB / swap 0 / 128 pids. |
| MT-07 | PASS | Sin sockets de gestión; escritura en `/input` y `/etc` falla; `/work` rw. |
| MT-08 | PARTIAL | tmpfs 512 MiB / 64 MiB verificados; red sin rutas (config); saturación bajo carga y prueba funcional de red siguen pendientes para la VM de referencia. |
| MT-09 | PASS | Sin contenedores ni `/tmp/latex-job-*` residuales, incluido tras SIGINT. |
| MT-10 | PASS | 12/12 pruebas (4 originales + 8 nuevas de contratos con MockExecutor), `go vet`, `sh -n compile.sh`, `gofmt` OK. |
| Señal SIGINT (nueva v0.2) | PASS | SIGINT a la CLI con trabajo activo: `job interrupted: context canceled`, contenedor eliminado por limpieza diferida, sin directorio de salida. Cubre "limpieza al recibir señales". |

Criterio de salida v0.2: mismas pruebas de v0.1 superadas y contratos del ejecutor cubiertos con ejecutor simulado; ejecución intercambiable sin cambios en la CLI (flags idénticos). Pendiente para promoción: re-validación en VM Arch y MT-08 completo.

## Registro de ejecución — v0.3 (Compile API)

2026-11-27, mismo entorno que v0.1/v0.2 (Ubuntu 22.04, Podman 3.4.4 rootless, usuario `latex`). Servidor `cmd/latex-api` en 127.0.0.1:8080 con token de portador, trabajos en `/home/latex/lsr-v02/api-jobs`, concurrencia 2, cola 8. Pruebas de contrato automáticas: 12/12 en `internal/api` (ciclo, auth, idempotencia, cancelación en ejecución y en cola, cola llena, rate limit, validación de subida, recuperación, aislamiento del input). Nota: el reader multipart de Go aplica `filepath.Base` a los nombres; `cleanName` es la segunda capa.

| ID | Estado | Evidencia |
| --- | --- | --- |
| MT-11a Auth | PASS | Sin token y con token erróneo: 401 en `/v1/jobs`; `/healthz` libre: 200. |
| MT-11b Ciclo | PASS | POST multipart con `main.tex` → 202 + id; poll → `succeeded` (0.45 s, compilación real); `GET artifacts/output.pdf` → PDF válido con `pdftotext` ("Hello from LaTeX Sandbox Runner."), cabeceras `attachment`, `nosniff`, `application/octet-stream`. |
| MT-11c Cancelación real | PASS | Trabajo lento en `running` con contenedor activo (`a51318b8ae98`); DELETE → `cancelling` → estado final `cancelled` con `job interrupted: context canceled`; contenedor eliminado (~14 s de limpieza); sin residuales. |
| MT-11d Recuperación | PASS | SIGKILL al servidor con trabajo activo → contenedor huérfano; reinicio → job marcado `failed` ("interrupted by server restart"), huérfano recolectado (`removed orphan container`), servidor escuchando. |
| MT-11e Contratos | PASS | `go test ./internal/api/`: 12/12 (3 ejecuciones consecutivas sin flakes). |

Criterio de salida v0.3: trabajos asíncronos consultables y cancelables, sin pérdida silenciosa de estados (job.json persistido por transición) ni acceso no autorizado a resultados (token obligatorio, artefactos solo por nombre permitido). Pendiente: re-validación en VM de referencia.

## Registro de ejecución — v0.4 (Multi-tenant Worker)

2026-11-27, mismo entorno que v0.1–v0.3. Servidor con archivo de tokens `<token> <tenant>` (dos tenants sintéticos: `tenant-alpha`, `tenant-beta`), `-quota 2 -retention 1h`, trabajos en `/home/latex/lsr-v02/api-jobs-mt` (subdirectorios por tenant). Pruebas de contrato automáticas: 17/17 en `internal/api` (12 previas migradas a tokens multi-tenant + aislamiento, cuota por tenant, métricas, retención, idempotencia por tenant), 3 ejecuciones consecutivas sin flakes.

| ID | Estado | Evidencia |
| --- | --- | --- |
| MT-12a Aislamiento | PASS | Job de `tenant-alpha` → `succeeded`; `tenant-beta` obtiene 404 en GET, DELETE y artefacto del job ajeno (oculta existencia); el propietario sigue operando con 200. |
| MT-12b Almacenamiento | PASS | `api-jobs-mt/tenant-alpha/<id>/` y `tenant-beta/<id>/` separados; `job.json` incluye `Tenant`. |
| MT-12c Cuota por tenant | PASS | Con quota=2: dos jobs lentos de alpha en `running` → tercer submit → 429 `tenant quota exceeded`; beta no afectado (202). Contadores finales: alpha 1 succeeded + 2 cancelled, beta 2 succeeded. |
| MT-12d Métricas | PASS | `/metrics` con token: `jobs_total{tenant,state}` y `queue_depth` en formato Prometheus; sin token: 401. Sin contenido de documentos. |
| MT-12e Cancelación multi-tenant | PASS | DELETE de los dos jobs lentos de alpha → `cancelled` (`job interrupted: context canceled`), contenedores eliminados, shutdown graceful del servidor (SIGTERM, cola drenada). |
| MT-12f Contratos | PASS | `go test ./internal/api/`: 17/17; `go vet`, `gofmt`, `go build` OK. |

Criterio de salida v0.4: beta privada con identidades sintéticas cumplido; sin acceso público a documentos no confiables (404 a jobs ajenos, tokens por tenant, cuota y retención activas). PostgreSQL/Redis evaluados: no necesarios para beta privada (FileJobStore + canal en memoria suficientes; reevaluar por carga). Pendiente: re-validación en VM de referencia.

## Registro de ejecución — v0.5 (Aldine Adapter)

2026-11-27, mismo entorno que v0.1–v0.4. Aldine fijado en `61c7dd9` (v1.26.0, `/root/Aldine`). Adaptador `cmd/aldine-adapter` en :4020 (contrato del compiler de Aldine) delegando en `latex-api` :8080 (tenant `aldine`), `DATA_DIR` sintético con 4 proyectos. Cambios de fondo requeridos: `compile.sh` con `-f` (corre hasta el final, exit != 0 si hubo errores — semántica de Aldine) y `-cd` + `ROOT_FILE` (root en subdirectorio, paths relativos al dir del root); upload multipart del API ahora preserva subdirectorios (el reader de Go aplicaba `filepath.Base`; se lee el header crudo, `cleanName` sigue siendo la capa sanitizadora); campo `rootFile` en el submit validado con `runner.ValidRootFile`. Bug de carrera corregido: cancelar un job en cola mientras el worker lo desencola podía resucitarlo (la rama queued de DELETE ahora cancela el contexto). Pruebas automáticas: 25/25 (17 API + 4 adaptador + 4 runner), 3 corridas sin flakes.

| ID | Estado | Evidencia |
| --- | --- | --- |
| MT-13a Ciclo top-level | PASS | `POST /compile {projectDir}` (rootFile default main.tex) → `ok:true`, `pdf:".aldine-out/main.pdf"`, log TeX completo, `durationMs` real (11 s frío). |
| MT-13b Root en subdirectorio | PASS | root `paper/paper.tex` con `\input{../shared/macros.tex}` → `ok:true`, `pdf:"paper/.aldine-out/paper.pdf"`; PDF válido con `pdftotext` ("Paper Subdir from a subdirectory root."). `-cd` hace que los paths relativos resuelvan como en Aldine. |
| MT-13b Errores con `-f` | PASS | Documento con `\ComandoInexistente` → `ok:false`, PDF completo (`pdfFresh:true`), `errors:[{file:"main.tex", line:3, message:"Undefined control sequence."}]` con paths de proyecto. |
| MT-13c Cancelación | PASS | Compile lento en curso → `POST /stop` → `{ok:true, stopped:1}`; el `/compile` bloqueado responde `{ok:false, stopped:true, log:"", errors:[]}` (~14 s, contenedor eliminado). |
| MT-13d SyncTeX | PASS | Forward `paper/paper.tex:3` → `{page:1, x:155.49, y:134.76, ...}` (números, no strings); inverse página 1 → `{input:"paper/paper.tex", line:4}` — paths de contenedor (`/work/project/paper/./paper.tex`) mapeados a proyecto. Lookups en contenedor efímero `--network=none` con la imagen del sandbox (`--entrypoint synctex`); el `synctex.gz` no confiable nunca se parsea fuera de aislamiento. |
| MT-13e Contrato y negativas | PASS | `engine:"xelatex"` → 400 (pdfLaTeX only); `projectDir:"../../etc"` → 400; root inexistente → 400; `clean:true` limpia `.aldine-out` y recompila; `/health` `{ok:true, texlive:unknown, thumbnails:"none", latexindent:{available:false}}`; `/catalog` `{classes:[]}`; `/format` → 404. |
| MT-13f Contratos | PASS | `go test ./...`: 25/25; `go vet`, `gofmt`, `go build` OK. |

Criterio de salida v0.5: el sandbox nunca monta el volumen de Aldine (upload multipart efímero; el adaptador es el puente). Auditoría de auxiliares: preamble-cache no delegado (compile siempre completo, `preambleCache` omitido — tolerado), miniaturas no renderizadas (`thumbnails:"none"`, el editor no muestra miniatura), `/format` 404 ("unavailable"), catálogo vacío (sin clases publisher en la imagen). MT-01/MT-02 re-validados con la imagen reconstruida (`-f`/`-cd`): hello OK con PDF válido; documento con error → exit 1 + `./main.tex:3: Undefined control sequence.` en output.log.

## MT-14 — E2E dos usuarios, stack completo de Aldine (2026-11-28)

Stack: latex-api :8080 + aldine-adapter :4020 (DATA_DIR compartido) + app-server Aldine `61c7dd9` en :3000 (Node v22 `tsx`, SQLite, `AUTH_ENABLED=1`, `ALDINE_SIGNUP=open`, sin SMTP — tokens de confirmación/invitación logueados server-side y en la respuesta de `/share`). Todo corriendo como el usuario `latex` (mismo usuario que el sandbox rootless). Compilaciones reales vía podman.

| Paso | Resultado | Evidencia |
|---|---|---|
| MT-14a Registro y confirmación | PASS | `POST /api/auth/register` × 3 (alice, bob, carol) → sesión inmediata; `emailPending` limpiado con el token del log del server. |
| MT-14b Proyecto + invitación | PASS | alice crea proyecto (`rootFile: main.tex`, `engine: pdf`); `/share` con bob → invitación visible al owner (`/invite/<token>`); bob `/accept` → `isMember:true, canEdit:true`. |
| MT-14c Misma rama | PASS | alice añade `part.tex`, bob edita `main.tex` (PUT `/file`); compile de alice → PDF con AMBAS ediciones: "Base text by Alice. Bob edited this line too. Text by Alice in part.tex."; bob también compila la misma rama. |
| MT-14d SyncTeX vía app-server | PASS | forward `main.tex:5` → `{page:1, x:169.1, y:265.8}`; inverse `{page:1,x:100,y:100}` → `{input:"main.tex", line:8}` (path de proyecto). |
| MT-14e Ramas distintas | PASS | bob crea `bob-branch` desde main, edita, compila → su PDF con "BOB BRANCH ONLY CHANGE."; alice recompila main → SIN ese cambio (aislamiento de worktrees). `.aldine-out` separados en `projects/<id>/` y `worktrees/<id>/bob-branch/`. |
| MT-14f Negativa | PASS | carol (registrada, no miembro): 403 en GET proyecto, compile, PUT file y output. |
| MT-14g Concurrencia | PASS | compiles paralelos de main y bob-branch → ambos `ok:true` (~604ms, jobs separados del tenant `aldine`). |

Criterio de salida v0.5 cumplido: integración funcional con el stack completo de Aldine sin montar su volumen en los jobs.

## MT-15 — Regresión CLSI de Overleaf CE (2026-11-28)

Stack: latex-api :8080 + overleaf-adapter :4030 + CLSI de Overleaf CE (`e039ad2`) en contenedor podman :3013 (`--userns=keep-id`, `DOCKER_RUNNER=true`, `SANDBOX_ADAPTER_URL` al adaptador, `umask 022` para que el nginx del CLSI sirva los outputs). El CLSI llama al adaptador con el `DockerRunner.js` original montado read-only. Peticiones directas al CLSI con el formato de `RequestParser` (docs, resources, rootResource, options).

Hallazgos de fondo (v0.6): (1) bug de podman 3.4.4 — con `--userns=keep-id --user 1005:1005` el attach pierde el buffer de stdout al exit del contenedor y trunca streams grandes en fronteras de bloque tar (106496/237568/311296 bytes observados); `--timeout` de run lo agrava. Solución: el tar de resultados ya no viaja por stdout — `compile.sh` lo escribe a `$RESULT_TAR` (volume efímero `/output` montado por el runner) y `podman.go` lo lee del host; límite `maxOutput` 32 MiB aplicado al tar. (2) bug del adaptador: `handleResult` borraba el job del map antes de entregarlo → el `/stop` posterior no encontraba el job y el compile seguía hasta el final; ahora se borra tras `<-j.done` (y `handleStop` borra+cancela). (3) `options.timeout` del CLSI va en SEGUNDOS (RequestParser multiplica ×1000).

| ID | Estado | Evidencia |
| --- | --- | --- |
| MT-15a Compilación básica | PASS | `POST /project/:id/compile` → `compile:success`, `outputFiles` log/pdf/stdout/synctex.gz servidos por el CLSI; PDF válido con `pdftotext`. |
| MT-15b Error de sintaxis | PASS | `\ComandoInexistente` → `compile:failure`... status `failure` con output.log; `-file-line-error` en output.log. |
| MT-15c Root en subdirectorio | PASS | root `sub/paper.tex` con `\input{../shared/macros.tex}` → success; PDF con el contenido de ambos. |
| MT-15d XeLaTeX no soportado | PASS | `options.compiler:"xelatex"` → failure con mensaje claro (imagen pdfLaTeX only). |
| MT-15e SyncTeX forward | PASS | `POST /project/:id/sync/code {file, line, column}` → `{pdf:[{page:1, h:133.77, v:136.70, ...}]}`. |
| MT-15f SyncTeX inverse | PASS | `POST /project/:id/sync/pdf {page, h, v}` → `{code:[{file:"main.tex", line:4, column:-1}]}`. |
| MT-15g Wordcount | PASS | `POST /project/:id/wordcount` → `texcount` con `textWords:7`. |
| MT-15h Doc grande | PASS | 20000 párrafos (~4.5 s de latexmk): tar de 2.3 MB entregado íntegro vía `$RESULT_TAR` (regresión del bug de attach), PDF con "Slow compile paragraph number 19999". |
| MT-15i Aislamiento concurrente | PASS | compiles paralelos de dos proyectos → success ambos, buildIds separados, outputs correctos por proyecto. |
| MT-15j Stop | PASS | compile lento en curso → `DELETE /project/:id/:buildId` → `204`; job `terminated` en el CLSI y el API en ~4 ms (regresión del bug de handleResult). |
| MT-15k Timeout | PASS | `options.timeout:1` → `terminated` en 1.0 s (unidades en segundos confirmadas). |
| MT-15l Contratos | PASS | `go test ./...` (API+adapter+runner), `go vet`, `gofmt`, `go build` OK; imagen sandbox reconstruida. |

## MT-16 — E2E dos usuarios, stack completo de Overleaf CE (2026-11-28)

Stack completo en podman rootless (usuario `latex`): `ol-mongo` (mongo:8.0, replica set `overleaf`, :27017), `ol-redis` (redis:6.2, :6379), `overleaf-web` (imagen sharelatex:latest, :3010) con `CLSI_HOST` apuntando al CLSI externo del sandbox (:3013) — el `env.sh` del image hard-exportea `CLSI_HOST=127.0.0.1`, se monta un env.sh corregido read-only. Red CNI del host rota → todo por puertos publicados + IP LAN del host. El registro del build está deshabilitado (register.pug sin formulario) → usuarios creados directo en mongo (`hashedPassword` bcrypt, `analyticsId` obligatorio, `emails[].confirmedAt`); bob añadido a `collaberator_refs` del proyecto (la invitación por email requiere SMTP y `projectInvites` solo guarda `tokenHmac`). Tras cada boot del web hay que re-chownear el data dir al usuario `latex` (el init del image chownea a www-data).

| Paso | Resultado | Evidencia |
|---|---|---|
| MT-16a Login y proyecto | PASS | alice@overleaf.local (admin) login con sesión real (csrf + cookie) → `POST /project/new` → proyecto `6b09c7a77e824d5e862beb3a`. |
| MT-16b Upload | PASS | `POST /Project/:id/upload?folder_id=<rootFolder>` (qqfile+name) → `{success:true, entity_id}`. |
| MT-16a Compile de alice vía web | PASS | `POST /project/:id/compile` → `status:success` (~608 ms); job confirmado en el log del API; PDF servido por el nginx del CLSI (16979 B, "Alice wrote this line."). |
| MT-16c Colaborador | PASS | bob login, abre el proyecto (200), reemplaza main.tex (upload mismo nombre → mismo entity_id), recompila → PDF con AMBAS líneas: "Alice wrote this line. Bob appended this line." (17423 B). |
| MT-16d SyncTeX vía web | PASS | `/sync/code?file=main.tex&line=4&buildId=..&editorId=<uuid>` → `{pdf:[{page:1, h:133.77, v:146.72}]}`; `/sync/pdf?page=1&h=100&v=100` → `{code:[{file:"main.tex", line:6}]}` (requiere `buildId` y `editorId` en el query). |
| MT-16e Wordcount vía web | PASS | `GET /project/:id/wordcount?file=main.tex` → `texcount.textWords:17`. |
| MT-16f Aislamiento | PASS | builds por usuario (`/user/:uid/build/...`), compile dirs separados por proyecto-usuario; MT-15i cubre concurrencia entre proyectos. |

Criterio de salida v0.6 cumplido: compilación real desde Overleaf CE (editor web → CLSI → adaptador → API → sandbox), un sandbox efímero por trabajo, sin acceso a datos de otros proyectos. Evidencia: `evidence/ol-e2e-alice.pdf`, `evidence/ol-e2e-both-users.pdf`.

## MT-17 — Compilación incremental vía Overleaf CE (2026-11-28)

Mismo stack que MT-16 (latex-api + overleaf-adapter + CLSI externo + web). Doc de prueba: 100 secciones con TOC y refs cruzadas (3 pases de pdflatex en frío). Cambios de fondo: `compile.sh` exporta los aux `output.*` en el tar (allowlist de nombres fijos en `fs.go`, `runner.Aux`) y mueve cualquier `output.*` del input al outdir antes de latexmk (con `touch`: el `cp` renueva mtimes de fuentes y un destino más viejo fuerza rerun aunque los checksums digan vigente); el adaptador copia los aux de vuelta al compile dir del CLSI (que los conserva entre compiles, como el CLSI nativo) y cachea en memoria el último PDF por compile dir (el CLSI borra los outputs del build anterior antes de cada compile — capturado con watch de 50 ms — lo que costaba un pase extra por `no_dest`).

Hallazgo crítico: el copyback de aux solo ocurre en compiles con éxito. El `fdb_latexmk` de un run fallido registra el estado de error y latexmk se salta el siguiente run (sin `output.log` nuevo); con el gate, un compile roto recompilado dos veces da `output.log` fresco ambas veces.

| Paso | Resultado | Evidencia |
|---|---|---|
| MT-17a Baseline fría | PASS | Doc 100 secciones vía API: 2667/2565 ms, 3 pases. Doc chico: 650–753 ms, 2 pases. |
| MT-17b Warm sin cambios | PASS | Vía web (compile dir con aux + PDF inyectado): 622 ms, **0 pases** ("All targets () are up-to-date"), 4.4× vs frío. |
| MT-17c Warm con edición | PASS | Edit de una línea vía web: 1229 ms, 1 pase, PDF con "EDITED-INVALIDATION" (la invalidación por checksums de fdb_latexmk funciona). |
| MT-17d Error repetido | PASS | Doc con `\undefinedmacro` 2× seguidas vía CLSI: `status:error` con `output.log` servido ambas veces; sin aux venenoso en el compile dir. |
| MT-17e Stop | PASS | Doc lento en curso → `POST /project/:id/user/:uid/compile/stop` → 204 en 5 ms; compile `terminated`. (La ruta de stop del CLSI es POST compile/stop, no DELETE build/:id.) |
| MT-17f Timeout | PASS | `options.timeout:1` → `terminated` (re-validado con imagen nueva). |
| MT-17g Contratos | PASS | `go vet`, `gofmt`, `go test ./...` OK; imagen y binarios reconstruidos. |
| MT-17h Motores | EVAL | Imagen: xelatex NO, lualatex presente (no cableado), bibtex SÍ, biber NO. pdfLaTeX-only documentado; fdb/fls agnósticos del motor. |

Criterio de salida v0.7 cumplido: mejora medida (4.4×) sin regresiones de aislamiento ni consistencia.

Referencia de opciones de runtime: https://docs.podman.io/en/stable/markdown/podman-run.1.html

## MT-18 — Adversariales, carga y runtime reforzado (2026-11-28)

Mismo stack que MT-16/17. Adversariales vía multipart directo al API (aux fabricados); carga vía burst de 10 submits concurrentes (doc de 100 secciones, config default: quota=4, concurrency=2, queue=64, rate=60/min).

Hallazgos de la prueba de carga (fixeados en esta sesión): (1) la cuota por tenant contaba en disco y perdía la carrera contra submits concurrentes — 10/10 aceptados con quota=4; ahora es un contador en memoria con check+inc atómicos y release al llegar a estado terminal (`TestTenantQuotaBurst`). (2) Los rechazos tempranos (rate/quota/queue) respondían sin drenar el body → el cliente recibía ECONNRESET a mitad del upload en vez del 429/503 (cebo de retries); ahora `drainBody` (tope 64 MB) entrega el estado limpio.

| Paso | Resultado | Evidencia |
|---|---|---|
| MT-18a Aux cross-doc | PASS | Fuentes de doc B + aux y PDF del doc A → `succeeded`, PDF = "Doc B DIFFERENT content." (los checksums de fdb_latexmk fuerzan rerun; el estado inyectado no puede servir contenido ajeno). |
| MT-18b fdb corrupto | PASS | `output.fdb_latexmk` = basura binaria + PDF ajeno → `succeeded` (latexmk descarta el fdb inválido y reconstruye). |
| MT-18c Nombres hostiles | PASS | `output.aux/../evil` → 400 en upload (cleanName); `sub/output.aux` → aceptado pero ignorado por el move loop (solo matchea `output.*` en raíz). |
| MT-18d Tamaños | PASS | aux de 33 MB → 400 (límite de input 32 MB); aux de 20 MB de basura → `failed` acotado con `output.log`/`compile.log` (auto-DoS del propio tenant, sin romper límites ni colgar el worker). |
| MT-18e Carga | PASS | Burst de 10: 4×202 + 6×429 limpios (0 RST), 4 succeeded en 5.5 s (lineal con concurrency=2). Re-burst post-fix: idéntico. |
| MT-18f Quota TOCTOU | PASS | Pre-fix: 10/10 aceptados (contador en disco perdía la carrera). Post-fix: contador en memoria atómico → 4/10; `TestTenantQuotaBurst` verde. |
| MT-18g gVisor | PASS | runsc `release-20261123.1` en podman ROOT: FUNCIONA — hello 0.72 s vs runc 0.62 s (+16%), doc 100 secciones 3.73 s vs 2.62–2.72 s (+38%). Rootless con podman 4.9.3 (lab Ubuntu 24.04, 2026-11-29): EJECUTA compiles reales con `--runtime-flag=ignore-cgroups` (hello 0.51 s vs crun 0.36 s, +42%; doc 100 secciones 1.68 s vs 1.17 s, +43%; PDFs válidos), PERO los límites cgroup NO son aplicables: podman rootless pasa cgroupsPath vacío y runsc fuerza `/<id>` (EPERM fatal sin el flag); con cgroupfs runsc escribe controllers en TODOS los ancestros (`user.slice` es root-owned → EPERM); el modo systemd de runsc conecta al bus del sistema (denegado para usuario); `--rootless` (que toleraría EPERM) es rechazado por `runsc create`. Conclusión: gVisor rootless sin límites no es aceptable para este sandbox → la vía endurecida sigue siendo gVisor en workers root-en-VM (root: +38%, límites aplicados). La actualización a podman ≥4.x por sí sola NO desbloquea gVisor rootless productivo. |
| MT-18h Contratos | PASS | `go vet`, `gofmt`, `go test ./...` OK; chain web→CLSI→adaptador→API re-verificado post-restart (`status:success`, aux en outputFiles). |
| MT-19 Recuperación kill -9 | PASS | (2026-11-29, lab Ubuntu 24.04 + podman 4.9.3 rootless, API real con contenedor real): job `running` → `kill -9` del API → contenedor `latex-job-*` queda huérfano y visible (`podman ps -a`) → restart del API → `recovered job: failed (interrupted by server restart)` + `removed orphan container` → sin huérfanos, job terminal `failed`, submit nuevo `succeeded` (cuota sin slots filtrados, ver `TestQuotaAfterRestart`). |

Criterio de salida v1.0: decisión go/no-go explícita en `SECURITY.md` (GO condicionado a beta privada; NO-GO para SaaS público).

## MT-20 — Imagen TeX Live full y pruebas funcionales multilibrería (2026-12-20)

Entorno: WSL2 Debian, Podman 5.4.2 rootless (cgroups v2, usuario `natalia`), Go 1.24.4, poppler 25.03.0 (`pdfinfo`/`pdftotext`). Imagen construida desde el checkout de Windows con `scripts/functional-latex-tests.sh`; base `debian:bookworm-slim@sha256:e67eeead…` fijada por digest. `Containerfile` pasa de la selección reducida a `texlive-full` + `latexmk` + `ca-certificates`: 521 paquetes nuevos, 3897 MB descargados, 7283 MB instalados, ID `d943f2ef901c…`, tamaño 4 515 504 304 bytes. Tag `localhost/latex-sandbox-runner:dev` y `:full`. `go vet ./...`, `go test ./...` (5 paquetes) y `go build -buildvcs=false` OK.

| Paso | Estado | Evidencia |
|---|---|---|
| MT-20a Imagen full | PASS | `kpsewhich`: `pgfplots.sty`, `newtxtext.sty`, `beamer.cls`, `biblatex.sty`, `siunitx.sty` presentes en `/usr/share/texlive/texmf-dist/...`; `biber version: 2.18`. El conjunto reducido anterior no tenía TikZ/pgfplots, fuentes extra ni Biber. |
| MT-20b Hello (regresión) | PASS | exit 0; PDF 1 página con `Hello from LaTeX Sandbox Runner.`; `output.log`, `compile.log` y `output.synctex.gz` (`gzip -t`) válidos. Evidencia `/tmp/lsr-functional.PKmMuehx/evidence/hello.txt` (re-ejecución final; mismo resultado en las corridas anteriores). |
| MT-20c Multilibrería | PASS | `examples/multilib`: exit 0, PDF 2 páginas, marcador `MULTILIB-SANDBOX-MARKER`, referencia resuelta con Biber (`Compilación aislada con TeX Live completo`), SynTeX gzip válido. Cubre `amsmath`, `amsthm`, `booktabs`, `siunitx`, `graphicx`, `enumitem`, `listings`, `hyperref`, `babel-spanish`, `biblatex`+Biber, `tikz` y `pgfplots`, con fuentes en `config/` y `sections/`. |
| MT-20d Beamer | PASS | `examples/beamer`: exit 0, PDF 2 páginas, marcador `BEAMER-SANDBOX-MARKER`; clase `beamer` del conjunto completo. |
| MT-20e Fuentes extra | PASS | `examples/fonts`: exit 0, PDF 1 página, marcador `FONTS-EXTRA-SANDBOX-MARKER`; `newtxtext`/`newtxmath` de `texlive-fonts-extra`. |
| MT-20f Negativa | PASS | Documento con `\ComandoInexistenteDePrueba`: exit 1, `compile.log` y `output.log` con `Undefined control sequence`, sin PDF válido tratado como éxito. |
| MT-20g Limpieza | PASS | `podman ps -a --filter name=latex-job-` vacío tras las 4 compilaciones y el caso negativo. |

Hallazgos corregidos durante la ejecución: (1) `compile.sh` tenía CRLF en el checkout de Windows → el shebang `#!/bin/sh\r` hacía fallar el entrypoint del contenedor (`exec container process ... No such file or directory`) y el runner no encontraba `result.tar`; se normalizó a LF y se añadió `.gitattributes` (`*.sh text eol=lf`) para evitar la recurrencia. (2) `babel-spanish` activa `>` como carácter especial, lo que rompe la sintaxis de flechas de TikZ (`->`, `>=Stealth` → `Missing \endcsname inserted`); los ejemplos usan la flecha con nombre `-{Stealth}` de `arrows.meta`.

Integración en CI: el job `functional` de `.github/workflows/ci.yml` (depende de `test`) instala Podman/uidmap/poppler, calcula un rango subuid/subgid propio por uid, delega `cpu cpuset io memory pids` al manager de usuario, espera el socket de systemd y falla si `podman info` no reporta `rootless=true` y cgroups v2. Después ejecuta el mismo script con `LAB=$RUNNER_TEMP/lsr-functional` y sube esa carpeta como artefacto `functional-evidence` también cuando falla. El YAML fue validado con `yaml.safe_load` y el suite se re-ejecutó localmente con `LAB` fijo (`/tmp/lsr-ci-local`): 4 positivos + 1 negativo PASS, sin contenedores residuales. La ejecución en el runner hospedado de GitHub no pudo reproducirse en este entorno; el preflight de aislamiento evita declarar PASS si el runner no ofrece cgroups v2 delegados.

Criterio de salida MT-20 cumplido: imagen full reproducible por digest, librerías verificadas dentro del contenedor y cinco compilaciones funcionales reales (4 positivos + 1 negativo) con artefactos validados. `compile.sh` sigue cableando solo pdfLaTeX: XeLaTeX/LuaLaTeX están presentes en la imagen pero no expuestos en el contrato.

## MT-23 — SyncTeX inverso con coordenadas decimales (HAR de producción, 2026-12-26)

HAR `latexbeta.nataliaperez.online.har` (vía Cloudflare Access): 4 entradas, sin HTTP ≥400, pero dos `POST /api/projects/4r2opv3rss/synctex` devolvían **HTTP 200** con `{"error":"invalid JSON body","ok":false}`. El payload era JSON válido con `x:393.7185…`, `y:498.0148…`: `cmd/aldine-adapter/main.go` declaraba `X`/`Y` como `int`, así que `json.Decode` rechazaba los decimales.

Correcciones encadenadas y verificadas:
1. `synctexBody.X/Y` → `float64` y `synctexInverseArg` con `%.3f`; regresión `TestSynctexInverseFloatCoords` en `cmd/aldine-adapter/synctex_test.go`.
2. El adaptador corría como `aldine` (uid 999 sin `newuidmap` usable) y su store rootless no tenía la imagen full → `exit status 125` (pull a `localhost:443`). Unidad cambiada a `User=latex`, `Group=aldine`, `UMask=0002`; `usermod -aG aldine latex`.
3. `handleSynctex` copia solo `main.pdf` + `main.synctex.gz` a un directorio temporal `0755` antes de montarlo (los `.aldine-out` son `0660`/`2770 aldine:aldine`, no legibles directamente por el contenedor rootless de `latex` → `error 13`).
4. Escritura de artefactos en `/compile` con `0o770`/`0o660` para que ambos usuarios publiquen sin `permission denied`.

Verificación: payload exacto del HAR con `compileId` vigente → `{"ok":true,"records":[{"input":"main.tex","line":604}]}`; con `compileId` antiguo → 409 `stale` esperado (ya no `invalid JSON body`). Suite de app completa PASS añadiendo SynTeX inverso de coordenadas decimales a los 3 proyectos.

## MT-22 — Shutdown automatizado y regresiones del Compile API (2026-12-24/25)

- **Shutdown en el suite de app**: `texentia-editor-aldine/scripts/hold-open.cjs` mantiene abierta la página del editor con la cookie de pruebas; `functional-app-tests.sh` reinicia `texentia-aldine.service` y exige `SIGTERM`/`flushing`/`flushed N project/branch(es); exiting`, sin `Failed with result 'timeout'` y en menos de 15 s. Resultado: **1 s**, limpio (evidencia `/tmp/app-shutdown.qvNAWdSl`). El suite además dispara compile si no hay resultado vigente en memoria (el reinicio lo borra). Opción `--no-shutdown` para omitirlo.
- **Regresiones del Compile API**: `scripts/functional-compile-api.sh` contra CT 103 (`/tmp/lsr-api-contract.BWCiEuUE`): healthz 200; POST sin token/inválido 401; job `succeeded` con 4 artefactos, `%PDF-`, SyncTeX gzip y cabeceras `attachment`/`octet-stream`/`nosniff`; `main.tex`, `../main.tex` y `..%2Fmain.tex` rechazados; `Idempotency-Key` devuelve el mismo id; error TeX → `failed` con log y sin PDF; `\loop\iftrue\repeat` en `running` → `DELETE` → `cancelled`; `/metrics` rechaza token no-admin y expone `jobs_total`/`queue_depth` al admin; sin contenedores residuales.
- **CI**: job `functional` ampliado con paso `Regresiones Compile API` (levanta `latex-api` efímero con tokens generados y `trap` de limpieza). YAML validado; `PODMAN_USER` hace el script portable entre CT 103 (rootless de `latex`) y GitHub runner. Suite de app completa: PASS en 5 fases.

## MT-21 — Suite funcional ampliada (2026-12-21)

`scripts/functional-latex-tests.sh` pasa las 6 fases: build full (capa apt en caché), `kpsewhich` de 7 paquetes + Biber 2.18, seis compilaciones (`hello`, `multilib`, `beamer`, `fonts`, `algorithms`, `spanish`), documento de 60 secciones (9 páginas, TOC y refs), concurrencia A/B con marcadores sin contaminar, allowlist de artefactos y permisos, cinco entradas inválidas (sin `main.tex`, symlink, 513 entradas, destino existente, error TeX) y limpieza sin contenedores. Evidencia `/tmp/lsr-functional.8aXXBroi`. Hallazgos corregidos al escribir los casos: `examples/spanish` necesitaba `booktabs` para `\toprule`, y el documento largo no puede usar el mismo directorio de entrada y salida.

Suite de app en CT 103 (`texentia-editor-aldine/scripts/functional-app-tests.sh`): `check-allowlist` 30/30, cuatro servicios activos, `compile ok=True` y PDF `%PDF-` válido en `ree6deozzb` (186 KB), `zaq1zxacdk` (156 KB) y `4r2opv3rss` (203 KB); consola del navegador sin errores en los tres; sin contenedores residuales. El capturador `scripts/error-capture.cjs` ignora `net::ERR_ABORTED` del PDF, que es ruido del iframe.

**Despliegue de la imagen full en CT 103 (2026-12-21)**: la imagen del VM era la antigua (`ee0d082a…`, 787 MB) y fallaba con `File 'algorithm.sty' not found` en 2 jobs. Se construyó `texlive-full` dentro del CT (root, `--network=host`, porque pasta no tiene `/dev/net/tun` en LXC; el build rootless falla con `setgroups`), se exportó/importó al store rootless y se etiquetó `:dev`/`:full` (`10d481e0…`, 4,52 GB). El disco del CT se amplió de 16 G a 40 G y se podaron las capas fallidas. Verificado con `kpsewhich` y un trabajo real vía API con `\usepackage{algorithm}`: `succeeded`, PDF `%PDF-1.5` de 44 KB. La imagen full tarda ~1m55s en este VM (1 CPU/2 GB) por el montaje de capas; el timeout del runtime se subió de 120 s a 300 s y el plazo del cliente de 135 s a 315 s (`internal/runner/podman.go`, `internal/runner/runner.go`), con `go vet`, `go test ./...` y build OK. Binarios desplegados con `replace-binaries.sh` (sin `Text file busy`).
