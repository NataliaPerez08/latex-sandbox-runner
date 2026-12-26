# Roadmap — LaTeX Sandbox Runner

Objetivo: un motor de compilación LaTeX independiente, integrable con Aldine y Overleaf CE, con aislamiento por trabajo. Este documento describe objetivos, no garantías de seguridad ni compromisos de fechas.

## v0.1 — Local Sandbox (actual)

- [x] CLI en Go, sin dependencias externas.
- [x] Implementación de ejecución efímera con Podman rootless y TeX Live (pdfLaTeX + latexmk).
- [x] Copia de entradas locales y validación de TAR de resultados.
- [x] Pruebas unitarias de validación de archivos y límites de flujo (superadas en el entorno de creación original).
- [x] Construir la imagen y ejecutar compilaciones reales.
- [x] Verificar PDF, logs, SyncTeX, fallos de compilación y concurrencia.
- [x] Verificar aislamiento de archivos, red y límites efectivos de recursos (configuración y límites verificados; saturación bajo carga pendiente, ver MT-08).
- [x] Verificar timeout y limpieza normal; documentar recursos huérfanos en cierre abrupto.

**Criterio de salida:** completar las pruebas obligatorias de `MANUAL_TESTS.md`, registrar evidencias y resolver fallos críticos. No equivale a aprobación para producción.

## v0.2 — Runtime Abstraction

- [x] Separar CLI, preparación de entradas, ejecución y almacenamiento de resultados.
- [x] Definir interfaces `Executor`, `JobStore` y `ArtifactStore`, con `context.Context`.
- [x] Definir modelo de trabajo, errores tipados, configuración validada y cancelación.
- [x] Mantener Podman como primer backend y la CLI compatible.
- [x] Añadir pruebas con ejecutor simulado e integración real en Linux.
- [x] Resolver manejo seguro de rutas, snapshots estables y limpieza al recibir señales. (Snapshot por copia acotada con contrato de directorio estable; la snapshot consistente desde editor es v0.5.)
- [x] Fijar imagen y dependencias; confirmar licencia del proyecto (Apache-2.0 adoptada; base fijada por digest, versiones apt registradas en evidencia).

**Criterio de salida:** mismas pruebas de v0.1 y contratos del ejecutor cubiertos; ejecución intercambiable sin cambios en la CLI.

## v0.3 — Compile API

- [x] API REST versionada, inicialmente local/privada: `POST /v1/jobs`, `GET /v1/jobs/{id}`, `DELETE /v1/jobs/{id}`, logs y artefactos.
- [x] Autenticación de servicios, límites de solicitudes y validación segura de entradas.
- [x] Cola acotada, concurrencia global, persistencia de estados e idempotencia.
- [x] Estados: queued, preparing, running, succeeded, failed, timed_out, cancelled; limpieza registrada por separado.
- [x] Cancelación real del contenedor, recuperación tras reinicios y recolección de trabajos huérfanos.
- [x] Health checks y pruebas de contrato.

**Criterio de salida:** trabajos asíncronos consultables y cancelables, sin pérdida silenciosa de estados ni acceso no autorizado a resultados.

## v0.4 — Multi-tenant Worker

- [x] Identidad de tenant derivada de autenticación; autorización de cada operación. (Token → tenant vía archivo `-token-file`; jobs ajenos responden 404 para ocultar su existencia.)
- [x] Cuotas por tenant, admisión de trabajos, límites globales y equidad de cola. (Cuota por tenant con escaneo stateless al submit (`-quota`, 429); equidad = tope por tenant, documentado; sin round-robin.)
- [x] Almacenamiento y retención separados; limpieza de entradas, resultados y logs. (`JobsDir/<tenant>/<id>/`, `-retention` con barrido cada 5 min.)
- [x] Métricas operativas sin datos privados de documentos. (`/metrics` Prometheus: `jobs_total{tenant,state}`, `queue_depth`; protegido por token.)
- [x] Evaluar PostgreSQL para metadatos y Redis/cola distribuida solo si la carga lo exige. (Evaluado: no necesarios para beta privada; FileJobStore + cola en memoria. Reevaluar por carga.)
- [x] Pruebas negativas de autorización, aislamiento y saturación. (17/17 contratos: aislamiento, cuota, métricas, retención, idempotencia por tenant; integración MT-12.)

**Criterio de salida:** beta privada con identidades sintéticas; sin acceso público a documentos no confiables.

## v0.5 — Aldine Adapter

- [x] Fijar commit de Aldine y documentar contrato de `/compile`, `/stop` y `/synctex`. (Aldine `61c7dd9` v1.26.0; contrato en `cmd/aldine-adapter/main.go` y README.)
- [x] Capturar snapshot consistente de proyecto/rama (incluidas ediciones colaborativas persistidas). (El app-server hace `ensureWorktree`+`flushBranchDocs` antes de llamar al compiler; el adaptador snapshottea ese estado en el momento de la petición — más consistente que el compiler original, que lee el dir durante latexmk.)
- [x] Asociar resultados a la revisión compilada y evitar publicar resultados obsoletos. (Artefactos escritos por el adaptador solo al terminar el job; `pdfFresh`/`synctexFresh` reales; el flujo compileId/mtime del app-server sigue intacto.)
- [x] Mapear rutas SyncTeX, errores y cancelación. (Lookups vía contenedor efímero con la imagen del sandbox; paths de contenedor → proyecto; errores `-file-line-error` re-relativizados; `/stop` → DELETE del job → `stopped:true`.)
- [x] Auditar preámbulos, miniaturas, formateo y otros procesos auxiliares. (Auditoría: preamble-cache no delegado — compile siempre completo; miniaturas no renderizadas (`thumbnails:"none"`); `/format` 404 ("unavailable"); catálogo vacío. Ver README.)
- [x] Pruebas con dos usuarios editando y compilando en la misma rama y ramas distintas. (E2E con el stack completo de Aldine: app-server con `tsx` + SQLite, `AUTH_ENABLED=1`, sin SMTP; flujo registro/invitación/aceptación, ediciones de ambos usuarios en un PDF, aislamiento entre worktrees, SyncTeX bidireccional, 403 a no-miembros y compiles concurrentes de ambas ramas. Ver MT-14.)

**Criterio de salida:** integración funcional sin montar el volumen completo de Aldine en los trabajos. (Cumplido: el sandbox recibe un upload multipart efímero; `DATA_DIR` nunca se monta en los jobs. E2E de dos usuarios con el stack completo en MT-14.)

## v0.6 — Overleaf CE Adapter

- [x] Fijar commit de Overleaf CE y revisar contrato público de CLSI/CommandRunner. (Monorepo en `e039ad2` (2026-09-17); contrato auditado: `DockerRunner.js` del CLSI llama `POST /run`, `POST /result`, `DELETE /:token`; el CLSI externo es open source — sin componentes de Server Pro.)
- [x] Implementar adaptador independiente sobre código abierto, sin componentes de Server Pro. (`cmd/overleaf-adapter` en :4030 con el contrato exacto de `DockerRunner.js`; el shim se monta read-only sobre el CLSI.)
- [x] Reutilizar preparación de archivos y publicación de resultados donde sea seguro. (El CLSI prepara el compile dir como siempre; el adaptador lo snapshottea y lo sube multipart al API; resultados copiados de vuelta al output dir del CLSI con modo 0644 para que el nginx del CLSI los sirva.)
- [x] Mapear cancelación, SyncTeX, logs, errores y operaciones auxiliares. (`/stop` → DELETE del job → `terminated`; lookups SyncTeX en contenedor efímero con la imagen del sandbox; `output.log`/`stdout`/`synctex.gz` publicados; wordcount delegado al CLSI nativo; `options.timeout` en segundos según RequestParser.)
- [x] Ejecutar regresiones de CLSI y del editor con múltiples usuarios. (MT-15: 11 casos incl. doc de 20000 párrafos, stop, timeout y aislamiento concurrente. MT-16: E2E stack completo — mongo RS + redis + sharelatex, alice/bob con sesiones reales, compile/synctex/wordcount/PDF vía web.)

**Criterio de salida:** compilación real desde Overleaf CE con un sandbox nuevo por trabajo y sin acceso a los datos de otros proyectos. (Cumplido: cada job del CLSI es un contenedor efímero con solo su upload; compiles de proyectos distintos corren aislados — MT-15i; E2E de dos usuarios en MT-16.)

## v0.7 — Incremental Compilation

- [x] Medir latencia base sin caché antes de optimizar. (Doc de 100 secciones con TOC+refs: frío 2729 ms / 3 pases de pdflatex; doc chico 650–750 ms / 2 pases. Medido vía API y vía web antes de tocar nada.)
- [x] Caché acotada y aislada por tenant, proyecto, rama/scope, archivo raíz, motor e imagen. (El compile dir del CLSI —por proyecto-usuario— es el caché de estado aux, como el CLSI nativo; el adaptador añade un caché en memoria del último PDF por compile dir, acotado a 100 dirs con clear total. Motor pdfLaTeX e imagen fijos.)
- [x] Tratar archivos auxiliares como no confiables; reutilizarlos solo dentro del sandbox. (Los aux viajan como bytes opacos upload→contenedor y solo latexmk los lee dentro del sandbox; nunca se parsean en el host. Allowlist de nombres fijos `output.*` en el tar.)
- [x] Invalidación, expiración, cuotas y exclusión de escrituras concurrentes. (Invalidación: checksums de `fdb_latexmk` —una edición fuerza rerun, verificado E2E— y copyback de aux solo en compiles con éxito: el fdb de un run fallido hacía que latexmk se saltara el siguiente. Expiración/cuota: ciclo de vida de los compile dirs del CLSI + tope del caché de PDFs. Concurrencia: lock por dir del CLSI; copyback last-write-wins, latexmk autocorrige.)
- [x] Evaluar XeLaTeX, LuaLaTeX, Biber y paquetes adicionales. (Estado en v0.7: xelatex NO (texlive-xetex ~100 MB, diferido), lualatex presente pero no cableado (pdfLaTeX-only), bibtex SÍ (`.bbl`/`.blg` en el set aux), biber NO. El mecanismo (fdb/fls) es agnóstico del motor. Actualización 2026-12-20: la imagen pasa a `texlive-full` y ya incluye XeLaTeX, LuaLaTeX y Biber 2.18, verificados junto con TikZ/pgfplots, Beamer y fuentes extra en MT-20; `compile.sh` sigue cableando solo pdfLaTeX.)
- [x] Comparar compilación fría y caliente con documentos representativos. (100 secciones vía web: frío 2729 ms/3 pases → tibio sin cambios 622 ms/0 pases (4.4×) → tibio con edición 1229 ms/1 pase con el PDF correcto. Ver MT-17.)

**Criterio de salida:** mejora medida sin regresiones de aislamiento, consistencia o compatibilidad. (Cumplido: 4.4× en recompiles sin cambios; MT-15 clave re-validada con la imagen nueva — éxito, error con output.log 2× seguidas, timeout y stop 204/terminated; aislamiento intacto: el sandbox sigue recibiendo solo su upload efímero.)

## v1.0 — Production Candidate

- [x] Evaluar y validar runtime reforzado (gVisor o microVM) en workers dedicados. (gVisor runsc `release-20261123.1` validado en podman root: hello +16%, doc de 100 secciones +38% (3.73 s vs 2.6–2.7 s). Rootless validado con podman 4.9.3 (MT-18g, v1.2): ejecuta con `--runtime-flag=ignore-cgroups` (+42%/+43%) pero los límites cgroup no son aplicables en esta release → workers endurecidos = gVisor root-en-VM; mantenido runc rootless para beta privada.)
- [x] Modelo de amenazas, auditoría independiente, pruebas adversariales y revisión de dependencias. (Modelo de amenazas, riesgos residuales y decisión en `SECURITY.md`; adversariales sobre la superficie aux: cross-doc poisoning → PDF correcto, fdb corrupto → rebuild, `..` → 400, subdir → ignorado, 33 MB → rechazado, 20 MB → fallo acotado (MT-18a–d); dependencias fijadas por digest con versiones registradas (v0.2); auditoría independiente NO realizada — condición del go/no-go público.)
- [x] Límites de recursos efectivos, control de artefactos y tratamiento seguro de contenido generado. (Límites verificados MT-08/MT-15 (timeout, terminación, red off); artefactos: allowlist estricta del tar, nunca extraído en host; contenido generado nunca se parsea fuera del sandbox; cuota por tenant con contador atómico en memoria (fix TOCTOU bajo burst) y rechazos tempranos que drenan el body (MT-18e/f).)
- [x] Pruebas de carga, recuperación de fallos, respaldos, alertas y runbooks. (Carga: burst de 10 → 4×202 + 6×429 limpios, 4 succeeded en 5.5 s lineal con concurrency=2 (MT-18e); recuperación: `Recover()` marca jobs no terminales tras restart + recolección de huérfanos (MT-12); respaldos/alertas/runbooks de producción NO implementados — condición del go/no-go público.)
- [x] Política de actualizaciones, retención y respuesta a incidentes. (En `SECURITY.md`: imagen por digest + re-validación MT-15/17 tras rebuild; `-retention` 24 h; incidentes = rotación de tokens + recrear worker sin estado persistente.)
- [x] Publicar documentación, licencia definitiva y contratos de integración. (README con contratos de API y adaptadores; Apache-2.0 (v0.2); ROADMAP + MANUAL_TESTS con evidencia reproducible.)

**Criterio de salida:** decisión explícita de go/no-go basada en pruebas y riesgo residual: **GO condicionado** a beta privada (aislamiento y adversariales PASS, carga correcta); **NO-GO** para SaaS público hasta auditoría independiente, runtime reforzado en workers dedicados y ops de producción. Ver `SECURITY.md`. El número de versión por sí solo no autoriza SaaS público.

## Principios y dependencias

Validar primero el ejecutor; luego API, control de tenants, adaptadores y caché. No añadir Kubernetes ni una cola distribuida antes de medir necesidad. Priorizar fallos de aislamiento, pérdida de datos y cancelación sobre optimizaciones. Los adaptadores deben respetar las licencias de sus proyectos upstream.
