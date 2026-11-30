# LaTeX Hosting Infrastructure — habilitación de beta privada

Estado: planificación / inventario pendiente. Fecha: 2026-11-29. Runner v1.3 (HEAD `e24454e`, SHA completo `e24454e44d375ab18b49add252205883dc01ab24`); confirmar que el checkout local coincide antes de desplegar. Aldine y adaptador: confirmar revisiones exactas probadas. No se ha accedido ni modificado ningún nodo.

## Objetivo
Publicar Aldine mediante HTTPS para cinco participantes invitados inicialmente, con compilación remota en LaTeX Sandbox Runner. Reutilizar dos nodos Proxmox, cuenta/zona Cloudflare y túneles existentes sin afectar sus servicios. Crear un túnel nuevo dedicado. No habilitar registro público, otros servicios ni administración por el túnel.

## Documentos y orden de uso

| Archivo | Uso |
| --- | --- |
| `docs/ACCESS_HANDOFF.md` | Información que el operador puede compartir y procedimiento seguro de acceso |
| `inventory/beta.example.yml` | Inventario editable sin secretos |
| `docs/ARCHITECTURE.md` | Topología, dimensionamiento, flujos y fronteras |
| `ROADMAP.md` | Fases, dependencias y criterios de salida |
| `docs/DEPLOYMENT.md` | Runbook de instalación, validación por etapas y rollback |
| `docs/CLOUDFLARE.md` | Alta de un túnel nuevo sin tocar los existentes |
| `docs/OPERATIONS.md` | Backups, monitoreo, incidentes, altas y bajas |
| `MANUAL_TESTS.md` | Pruebas de infraestructura y evidencias del gate BETA-01..12 |
| `SECURITY.md` | Política de seguridad anterior con adenda de infraestructura existente |
| `BETA_LAUNCH.md` | Checklist de aprobación, aceptación de riesgo y lanzamiento |

Primero completar inventario. Después aprobar arquitectura y cambios, crear VMs, desplegar componentes, validar por red privada, crear Access y túnel, probar desde Internet y abrir a invitados. La documentación es un plan, no un instalador ejecutado. El repo del Runner ya incluye `deploy/ansible/playbook.yml`, `deploy/systemd/latex-sandbox-runner@.service` y `deploy/monitoring/alerts.yml`: adaptarlos contra el inventario real en lugar de generarlos de cero; no inventar nombres de variables, flags ni contratos del Runner.

## Restricciones
- No cambiar redes, quorum, almacenamiento ni servicios existentes sin aprobación explícita.
- No compartir contraseñas, tokens, cookies, llaves privadas, archivos `.env` ni certificados de cuenta en el chat o Git. Los secretos se introducen localmente por el operador.
- No instalar servicios del editor/Runner en el hipervisor; VM KVM por función.
- Sin fallback de compilación local ni exposición de API/SSH/Proxmox.
- No abrir a participantes hasta pasar gate de seguridad; SaaS público NO-GO.
