# Roadmap — LaTeX Hosting Infrastructure

El Runner v1.3 está cerrado según el reporte del operador. Este roadmap es nuevo y no reabre sus fases funcionales. Todas las tareas de infraestructura pendientes salvo existencia reportada de nodos y Cloudflare.

## v0.1 — Discovery & Change Plan
- [x] Dos nodos Proxmox existentes (reportado).
- [x] Cloudflare y túneles existentes (reportado).
- [ ] Recibir inventario sin secretos, revisar capacidad, quorum, redes y servicios existentes.
- [ ] Obtener código/artefactos y políticas actuales del Runner y Aldine; fijar SHA/digests.
- [ ] Aprobar VMIDs, IPs, backups, ventana de cambios y reversión.
- **Salida:** inventario completo, sin cambios en nodos ni túneles.

## v0.2 — VM Provisioning & Network
- [x] Crear dos VMs KVM con recursos aprobados; configurar acceso administrativo y guest agent. (2026-11-30: VM 130/131, noble verificado, cloud-init, agent activo)
- [x] Aplicar segmentación, firewalls, actualizaciones; rutas IPv4 verificadas, sin ruta IPv6 default. (subnet 10.10.0.0/24 + INPUT/FORWARD DROP en nodos; hardening interno de VMs pendiente para D2/D3)
- [x] Validar no impacto en servicios existentes y quorum. (quorate 2/2, 15 CTs + VM 102 corriendo, cloudflared activo)
- **Salida:** VMs aisladas, administrables localmente, pruebas BETA-02 (origen), BETA-06 (red) parciales.

## v0.3 — Runner Deployment
- [x] Desplegar Runner fijado, Podman rootless y TeX Live; servicio persistente no privilegiado. (2026-11-30: v1.3.0, digest a98c5dd6, systemd; arranque tras reboot validado en BETA-11 parcial con fix 2431601)
- [x] Configurar API privada, token por tenant, cuota/retención/cache y concurrencia. (100.83.27.14:8080 via tailnet; tenant aldine; concurrency 2, quota 4, retention 24h)
- [x] Ejecutar pruebas reales, reinicio y regresiones MT-12/MT-18/MT-19 aplicables. (2026-11-30: BETA-07 PASS, BETA-08 PASS parcial, BETA-11 reboot PASS)
- **Salida:** BETA-06..08 sobre worker, sin exposición pública.

## v0.4 — Aldine Deployment
- [x] Desplegar versión probada y adaptador; sin fallback local. (2026-11-30: v1.26.0 61c7dd9 + adapter v1.3.0; compiler local deshabilitado; no-fallback verificado)
- [x] Configurar URL pública futura, autenticación, registro, almacenamiento. (AUTH_ENABLED=1, SIGNUP=approval, admin emails del operador; URL pública en D4; SMTP pendiente del operador)
- [x] Validar colaboración, PDF, logs, SyncTeX y permisos por red privada autorizada. (2026-11-30: BETA-05 PASS — UI real con dos cuentas, websocket, PDF `no-store`, SyncTeX bidireccional, terceros 401/403; plantillas con biblatex fallan por imagen sin `biblatex.sty`)
- **Salida:** aplicación funcional y confinada; BETA-05 parcial.

## v0.5 — Cloudflare Integration
- [x] Ruta beta publicada vía Public Hostname del túnel existente pve-tunnel (decisión del operador 2026-11-30, riesgo residual en SECURITY §14); origen loopback por túnel SSH autenticado, verificado E2E. (2026-11-30)
- [x] Create Access restrictivo antes de invitar usuarios (2026-11-30: app zone-scoped `latex-beta`, ID 563e9c87-1944-4dc6-8cf4-58889dedb6c7, dominio latexbeta.nataliaperez.online, sesión 8h, política Allow `beta-operador` solo `nataliaapr08@gmail.com`, sin Everyone/Bypass; URL sin sesión → 302 a `great-tuxers.cloudflareaccess.com`). Falta verificar con navegador desde datos móviles (BETA-02/03).
- [ ] Validar acceso externo, revocación, WebSockets, límites y no impacto en otros túneles.
- **Salida:** BETA-02..05 y BETA-09, sin alta de participantes aún.

## v0.6 — Backups & Restore
- [ ] Backup lógico consistente y cifrado externo; restauración aislada, permisos y documentos.
- [ ] Medir RPO/RTO y validar retención/borrado.
- **Salida:** BETA-10 PASS.

## v0.7 — Monitoring & Operations
- [ ] Métricas privadas, alertas, runbooks, reinicios y corte simulado de túnel.
- [ ] Documentar incidentes, soporte y cierre de emergencia.
- **Salida:** BETA-11 PASS.

## v0.8 — Security Acceptance
- [ ] Ejecutar gate BETA-01..12 completo sobre entorno final; resolver pendientes.
- [ ] Revisar SECURITY.md del Runner y riesgo residual, aviso de privacidad, canal de incidentes.
- **Salida:** aprobación explícita para beta cerrada, no SaaS público.

## v1.0 — Private Beta Launch
- [ ] Invitar hasta cinco usuarios, revisar feedback y recursos durante piloto.
- [ ] Validar exportación y baja; revisión semanal de seguridad y estabilidad.
- **Salida:** beta operativa y decisión explícita de continuar, ajustar o detener.
