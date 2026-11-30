# Operación del piloto

## Backups
- Respaldar Aldine (Git/proyectos, metadatos, usuarios/permisos y configuración) mediante procedimiento consistente soportado por versión desplegada. Capturar secrets indispensables cifrados con acceso separado. Snapshot Proxmox no sustituye backup lógico consistente. Cache descartable.
- Backup diario cifrado a destino fuera de ambos nodos y vivienda, con retención provisional de 14 días y revisión de capacidad. Usar Restic o alternativa aprobada. Credenciales locales, nunca en logs/chat. Guardar llave de recuperación separada y accesible al operador.
- Restaurar en VM aislada, sin publicar dominio ni enviar correo; validar integridad, proyectos, permisos, historial y compilación; medir RPO/RTO (objetivo provisional 24 h / 8 h). No restaurar tokens revocados. Prueba antes de lanzamiento y tras cambios importantes.

## Monitoreo y alertas
| Señal | Acción inicial propuesta |
| --- | --- |
| Tunnel/app/runner no disponibles | Verificar estado; bloquear nuevos jobs si riesgo de pérdida |
| Disco 80% / 90% | Avisar / pausar admisión y revisar retención |
| Backup fallido o >24 h | Reintentar y revisar; suspender alta de usuarios |
| Errores 429/5xx, cola, p95 | Comparar con baseline; ajustar concurrencia antes de ampliar piloto |
| Contenedores huérfanos | Aislar, reconciliar según versión, conservar evidencia si incidente |
| CPU/RAM sostenidas altas | Reducir carga y revisar margen de nodos |

Métricas y dashboards privados. Partir de `deploy/monitoring/alerts.yml` del repo del Runner (LatexRunnerDown, QueueSaturation, JobFailures, NoSuccess) y ajustar umbrales al piloto. Registrar estado de nodos y servicios actuales, sin leer documentos de otros usuarios. Probar alertas reales y recuperación tras reboot VM, fallo del Runner y corte simulado del túnel nuevo. No generar cortes en túneles existentes.

## Alta/baja de participantes
Alta: aceptar condiciones y aviso de privacidad, documento no sensible y copia local; agregar identidad a Access, crear/aprobar cuenta Aldine, verificar permisos y acceso; explicar exportación, soporte y ausencia SLA. Máximo inicial cinco. Baja: quitar allowlist, revocar Access y Aldine, comprobar WebSockets/reconexión, exportar/borrar según política y registrar expiración de respaldos. No almacenar lista de invitados en Git.

## Emergencia
1. Bloquear acceso beta y admisión de nuevos jobs; retirar ruta beta si procede, sin tocar otras rutas.
2. Aislar VM afectada a nivel firewall; preservar logs mínimos y evidencia sin exponer secretos.
3. Revocar tokens/sesiones comprometidos desde equipo confiable, evaluar alcance y notificar conforme a política aplicable.
4. Reconstruir desde versiones verificadas y restaurar copia probada. Repetir pruebas críticas; reapertura solo con aprobación expresa.

## Cadencia
Diaria: disponibilidad, backups, disco/cola y alertas. Semanal: parches/advisories, consumo, incidentes, feedback, inventario de accesos. Tras cambio: regresiones y revisión de SECURITY.md. Cierre: exportación, revocación de invitados, bloqueo de ruta y expiración de datos según política informada.
