# LaTeX Sandbox Runner

Motor de compilación LaTeX **independiente y aislado por trabajo**. Compila un proyecto local estable con `main.tex` dentro de un contenedor efímero rootless Podman y devuelve PDF, log y SyncTeX mediante un TAR validado.

CLI en Go sin dependencias externas en runtime. La documentación de este sitio se genera con [MkDocs Material](https://squidfunk.github.io/mkdocs-material/).

!!! warning "Alcance de seguridad"
    No es un servicio público ni una certificación de seguridad. El contenido generado (PDF, logs, SyncTeX, archivos auxiliares) se trata como **no confiable** y nunca se procesa fuera del aislamiento. Ver [Seguridad](operacion/seguridad.md).

## Qué resuelve

- **CLI local**: compila un directorio y escribe artefactos en un directorio nuevo (ver [Inicio rápido](guia/inicio-rapido.md)).
- **Compile API**: servicio HTTP privado con autenticación por token, cola acotada, cuotas por tenant, idempotencia, retención y recuperación tras reinicios (ver [Compile API](api/compile-api.md)).
- **Integraciones**: reemplaza el compiler de Aldine y el sandbox del CLSI de Overleaf CE sin montar el volumen completo de proyectos en los trabajos (ver [Integraciones](integraciones/aldine.md)).
- **Compilación incremental**: el estado auxiliar de latexmk se conserva entre compilaciones del mismo compile dir (4.4× en recompiles sin cambios).

## Estado

Versión v1.0.0 — **GO condicionado a beta privada**, **NO-GO para SaaS público** hasta completar auditoría independiente, runtime reforzado en workers dedicados y operaciones de producción. El número de versión por sí solo no autoriza exposición pública (ver [Roadmap](proyecto/roadmap.md)).

## Navegación

| Sección | Contenido |
| --- | --- |
| [Guía](guia/inicio-rapido.md) | Requisitos, ejecución, arquitectura y flags de todos los binarios. |
| [API](api/compile-api.md) | Endpoints, contrato multipart, estados, métricas y referencia Go generada. |
| [Integraciones](integraciones/aldine.md) | Adaptadores para Aldine y Overleaf CE. |
| [Operación](operacion/operacion.md) | Despliegue, recuperación, secretos y modelo de amenazas. |
| [Proyecto](proyecto/roadmap.md) | Roadmap por versión y registro de pruebas. |

## Fuentes canónicas

Este sitio es una vista navegable; la fuente de verdad sigue siendo la documentación del repositorio: `README.md`, `ROADMAP.md`, `MANUAL_TESTS.md`, `SECURITY.md`, `RUNBOOK.md` y `PRODUCTION_READINESS.md`.
