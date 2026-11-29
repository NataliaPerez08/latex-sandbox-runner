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
- [ ] Actualizar entorno Podman de laboratorio (requiere la VM: podman ≥4.x, p.ej. `pacman -S podman` en Arch)
- [ ] Validar gVisor rootless (requiere podman ≥4.x + runsc en la VM; re-ejecutar MT-18g)
- [x] Verificar cuotas después de reinicios (`TestQuotaAfterRestart`: sin slots filtrados, jobs recuperados terminales)
- [x] Auditar aislamiento de snapshots y caché (hallazgos en SECURITY.md, sección "Auditoría v1.2")
- [x] Revisar autenticación y rotación de tokens (constant-time ya existente; token-file 0600 ahora exigido al cargar; rotación = regenerar + reiniciar)
- [ ] Realizar auditoría independiente (externa por definición; condición del SaaS público)

## v1.3 — Production Operations
- [ ] Automatizar despliegue con Ansible
- [ ] Configurar servicios systemd
- [ ] Implementar monitoring y alertas
- [ ] Documentar backup y restauración
- [ ] Probar recuperación ante fallos
- [ ] Crear runbooks operativos

## v1.4 — Private Beta
- [ ] Desplegar Aldine con el Runner
- [ ] Desplegar Overleaf CE con el Runner
- [ ] Resolver SMTP e historial de Overleaf
- [ ] Incorporar equipos piloto autorizados
- [ ] Medir costos reales de operación
- [ ] Validar disposición a pagar
