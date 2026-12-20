# Pruebas

## Automáticas

```bash
go test ./...
go vet ./...
sh -n compile.sh
```

Las pruebas unitarias cubren allowlist de resultados, traversal, duplicados, enlaces, copia de entrada sin `.git`, límite del flujo, cuotas tras reinicio, métricas, retención e idempotencia por tenant. La suite completa corre en CI al integrar.

## Manuales e integración

Registro en `MANUAL_TESTS.md` (documento canónico con comandos, resultados esperados y evidencias). Usar una VM dedicada, cuenta sin privilegios y datos sintéticos; nunca documentos de clientes ni secretos reales. No desactivar restricciones si algo falla.

| ID | Cubre |
| --- | --- |
| MT-01 a MT-10 | Base: compilación, errores, validación de entradas, límites, timeout, limpieza, red y concurrencia |
| MT-12 | API multi-tenant: aislamiento, cuota, métricas, retención, idempotencia, recuperación |
| MT-14 | E2E Aldine: dos usuarios, misma rama y ramas distintas, SyncTeX, 403 a no-miembros |
| MT-15 | Regresión del contrato CLSI (11 casos, incl. 20000 párrafos, stop, timeout, aislamiento) |
| MT-16 | E2E Overleaf CE: mongo RS + redis + sharelatex, sesiones reales, PDF/SyncTeX/wordcount vía web |
| MT-17 | Incremental: frío vs tibio vs edición, PDF correcto |
| MT-18 | Adversariales (a–g): cross-doc poisoning, fdb corrupto, `..`, subdir, tamaño, carga, gVisor |
| MT-19 | Recuperación: kill -9, huérfanos, restart |

## Entorno de referencia

- MT-01 a MT-10 se ejecutaron el 2026-11-27 en Ubuntu 22.04 con Podman 3.4.4 rootless. MT-08 quedó parcial (falta saturación bajo carga y prueba funcional de red) y deben repetirse en la VM de referencia antes de promoción.
- El desarrollo es en **WSL2 Debian**; no validar contenedores en el host Windows.

## Criterios generales

- El directorio de salida debe ser nuevo y externo al proyecto de entrada.
- Un PDF parcial nunca cuenta como éxito.
- Mantener las pruebas de seguridad del sandbox como controles automatizados permanentes.
