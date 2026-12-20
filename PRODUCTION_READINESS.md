# Production Readiness

Estado v1.0.0: **GO condicionado** a beta privada multi-tenant (decisión y riesgo residual en [SECURITY.md](SECURITY.md)). Este documento lista las condiciones pendientes por fase antes de producción pública/SaaS. Ninguna fase habilita SaaS público por sí sola.

## v1.1 — Release Engineering
- [x] Confirmar licencia definitiva (Apache-2.0, desde v0.2)
- [x] Configurar CI/CD (`.github/workflows/ci.yml`: vet/test/build en push/PR; imagen en tags `v*`)
- [x] Generar binarios e imágenes versionadas (binario linux/amd64 en release; `ghcr.io/nataliaperez08/latex-sandbox-runner:v1.0.0`)
- [x] Fijar imágenes por digest (digest registrado en las notas de la release v1.0.0)
- [x] Generar SBOM (CycloneDX adjunto a la release)
- [x] Escanear dependencias y vulnerabilidades (trivy: 9 CVEs con fix disponible, 0 CRITICAL; reporte adjunto)
- [x] Publicar primera release (v1.0.0)

Nota: el paquete ghcr.io es privado por defecto; hacerlo público requiere un cambio manual en la UI (Package settings → Change visibility) — la API no lo expone.

## v1.2 — Security Hardening
- [x] Actualizar entorno Podman de laboratorio (lab con Ubuntu 24.04 + podman 4.9.3 + runsc `release-20261123.1` creado y validado; la repetición en la VM de referencia Arch sigue siendo requisito pre-promoción)
- [x] Validar gVisor rootless (MT-18g: ejecuta con `--runtime-flag=ignore-cgroups` pero los límites cgroup NO son aplicables en esta release → workers endurecidos = gVisor root-en-VM; podman ≥4.x solo no desbloquea)
- [x] Verificar cuotas después de reinicios (`TestQuotaAfterRestart`: sin slots filtrados, jobs recuperados terminales)
- [x] Auditar aislamiento de snapshots y caché (hallazgos en SECURITY.md, sección "Auditoría v1.2")
- [x] Revisar autenticación y rotación de tokens (constant-time ya existente; token-file 0600 ahora exigido al cargar; rotación = regenerar + reiniciar)
- [ ] Realizar auditoría independiente (externa por definición; condición del SaaS público)

## v1.3 — Production Operations
- [x] Automatizar despliegue con Ansible (`deploy/ansible/playbook.yml`: usuario dedicado, subids, linger, binarios de la release, imagen por digest, unidades, servicios)
- [x] Configurar servicios systemd (`deploy/systemd/latex-sandbox-runner@.service` template + env files por servicio)
- [x] Implementar monitoring y alertas (`deploy/monitoring/alerts.yml` sobre `/metrics` existente: API caída, cola saturada, ráfaga de fallos, sin éxitos)
- [x] Documentar backup y restauración (RUNBOOK.md: worker sin estado, solo token-file y env files; datos de usuarios en sus stacks)
- [x] Probar recuperación ante fallos (MT-19: kill -9 con job en curso → huérfano → restart → job failed + contenedor recolectado + submit nuevo OK)
- [x] Crear runbooks operativos (RUNBOOK.md: despliegue, operación, recuperación, rotación, upgrade, incidentes)
- [ ] Validar R3: `NoNewPrivileges=yes` sin rangos subuid (mapeo de un solo UID) en VM 140 y Worker, con `deploy/systemd/verify-r3.sh` (R3_DECISION.md)

## v1.4 — Private Beta
- [ ] Desplegar Aldine con el Runner
- [ ] Desplegar Overleaf CE con el Runner
- [ ] Resolver SMTP e historial de Overleaf
- [ ] Incorporar equipos piloto autorizados
- [ ] Medir costos reales de operación
- [ ] Validar disposición a pagar
