# Roadmap

Resumen navegable de `ROADMAP.md`. Objetivos, no garantías de seguridad ni compromisos de fechas.

## Versiones completadas

| Versión | Entrega | Criterio de salida |
| --- | --- | --- |
| **v0.1** Local Sandbox | CLI Go, Podman rootless, copia y validación de TAR, límites y timeout | Pruebas obligatorias de `MANUAL_TESTS.md` y fallos críticos resueltos |
| **v0.2** Runtime Abstraction | Interfaces `Executor`/`JobStore`/`ArtifactStore`, modelo de job, errores tipados, backend Podman | Contratos del ejecutor cubiertos; CLI compatible |
| **v0.3** Compile API | REST versionada, auth, cola, concurrencia, idempotencia, cancelación, recuperación, health checks | Jobs asíncronos consultables y cancelables sin pérdida silenciosa |
| **v0.4** Multi-tenant Worker | Token → tenant, cuotas, retención separada, métricas Prometheus, pruebas negativas | Beta privada con identidades sintéticas |
| **v0.5** Aldine Adapter | Contrato `/compile`, `/stop`, `/synctex`; snapshot consistente; E2E dos usuarios | Integración sin montar el volumen de Aldine en los jobs |
| **v0.6** Overleaf CE Adapter | Contrato de `DockerRunner.js` del CLSI; E2E con stack completo | Sandbox nuevo por trabajo, sin acceso a datos de otros proyectos |
| **v0.7** Incremental Compilation | Estado aux de latexmk, tratamiento no confiable, invalidación por checksums | 4.4× en recompiles sin cambios, sin regresiones |
| **v1.0** Production Candidate | Runtime evaluado, modelo de amenazas, adversariales, carga, políticas | GO condicionado a beta privada; NO-GO público |

## Detalles destacados

- **v0.4**: `JobsDir/<tenant>/<id>/`, cuota con escaneo stateless al submit (`-quota`, 429), equidad = tope por tenant (sin round-robin), `/metrics` protegido por token. PostgreSQL/Redis evaluados y descartados para beta privada (`FileJobStore` + cola en memoria).
- **v0.5**: Aldine `61c7dd9` (v1.26.0). Preamble-cache no delegado, miniaturas `none`, `/format` 404, catálogo vacío.
- **v0.6**: Overleaf monorepo `e039ad2`. El TAR de resultados pasa a `$RESULT_TAR` por un volumen efímero.
- **v0.7**: Medido vía web: frío 2729 ms / 3 pases → tibio 622 ms / 0 pases → con edición 1229 ms / 1 pase. Motor pdfLaTeX únicamente (lualatex presente sin cablear, biber no, bibtex sí).
- **v1.0**: gVisor `release-20261123.1` validado en podman root (+16 % hello, +38 % documento grande). Auditoría independiente **no** realizada: condición del go/no-go público.

## v1.2

Endurecimiento y auditoría del propio lab: fixes de autorización del adaptador Aldine, cuota de concurrencia por tenant, validación de gVisor rootless (MT-18g) y del contador de cuota tras reinicio. Ver historial de git y `SECURITY.md`.
