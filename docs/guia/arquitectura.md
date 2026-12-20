# Arquitectura

## Componentes

| Paquete | Responsabilidad |
| --- | --- |
| `main.go` | CLI: flags, señales y ensamblado del runner. Sin dependencias externas. |
| `internal/runner` | Interfaces `Executor`, `JobStore`, `ArtifactStore`; backend Podman; modelo de trabajo con estados y errores tipados; snapshot y validación de TAR. |
| `internal/api` | Servidor HTTP de la Compile API: autenticación, cola, cuotas, retención, métricas y recuperación. |
| `cmd/latex-api` | Binario del servicio local/privado. |
| `cmd/aldine-adapter` | Contrato JSON del compiler de Aldine sobre la Compile API. |
| `cmd/overleaf-adapter` | Contrato del `DockerRunner.js` del CLSI de Overleaf CE sobre la Compile API. |

## Flujo de un trabajo

1. **Snapshot local**: copia acotada de archivos regulares (32 MiB, 512 entradas, sin `.git` ni enlaces simbólicos). Se presupone un directorio estable controlado por el operador: no es un snapshot atómico ni un importador de archivos hostiles.
2. **Ejecución**: Podman rootless local, sin red, sin proxy heredado, sin capabilities, sin escalada, raíz solo lectura, entrada solo lectura, sin socket de gestión ni volumen de salida escribible en el host.
3. **Compilación**: pdfLaTeX + latexmk, sin shell escape ni archivos RC automáticos. tmpfs de 512 MiB, `/tmp` de 64 MiB, límite de 1 GiB RAM/swap combinado, 1 CPU, 128 procesos, timeout de runtime 120 s y plazo de cliente 135 s (más limpieza).
4. **Artefactos**: `compile.sh` escribe el TAR en `$RESULT_TAR` (volumen efímero `/output`); Go lo lee desde el host con límite de 32 MiB y stderr de 1 MiB, permite cuatro nombres fijos de archivos regulares, rechaza rutas y enlaces y escribe en un directorio nuevo y privado.
5. **Limpieza**: se intenta eliminar el contenedor al finalizar y al recibir `SIGINT`/`SIGTERM`. Un `SIGKILL` puede dejar recursos huérfanos: falta reconciliación persistente.

!!! note "Por qué el TAR no va por stdout"
    Podman 3.4.4 con `--userns=keep-id` trunca el attach en fronteras de bloque con streams grandes (regresión detectada en la integración con Overleaf). El TAR se escribe a un volumen efímero y se lee desde el host.

## Cola y aislamiento

La API mantiene una cola acotada (`-queue`), concurrencia global (`-concurrency`), rate limit (`-rate`), cuota por tenant (`-quota`, 429 al exceder jobs activos con contador atómico en memoria), retención (`-retention`, barrido cada 5 min) y presupuesto de almacenamiento (`-storage-budget-mib`). Los rechazos tempranos drenan el body antes de responder para evitar un reset a mitad del upload.

Cada token identifica un tenant; los jobs se almacenan en `JobsDir/<tenant>/<id>/` y las operaciones sobre jobs ajenos devuelven 404 para ocultar su existencia. La equidad de cola es un tope por tenant, sin round-robin. Los artefactos no se reutilizan entre tenants.

## Compilación incremental

El estado auxiliar de latexmk (`output.aux/fls/fdb_latexmk/toc/...`, nombres fijos por `-jobname=output`) viaja en el TAR con allowlist propia y el adaptador lo copia de vuelta al compile dir, que lo conserva como el CLSI nativo. `compile.sh` mueve cualquier `output.*` del input al outdir antes de compilar con `touch` (un `cp` renovaría los mtimes de las fuentes). La invalidación la hace latexmk mediante los checksums de `fdb_latexmk`; el copyback de aux solo ocurre en compilaciones con éxito. Los aux son bytes opacos: solo latexmk los lee dentro del sandbox.

## Decisiones registradas

- Sin Kubernetes ni cola distribuida antes de medir la necesidad; `FileJobStore` + cola en memoria bastan para la beta privada.
- Sin PostgreSQL ni Redis en esta fase; reevaluar por carga.
- gVisor validado: funciona con podman root (+16% hello, +38% doc grande); rootless con podman ≥4.x ejecuta pero sin límites cgroup aplicables. La vía endurecida es **gVisor root-en-VM**.
