# Production Readiness

Estado v1.0.0: **GO condicionado** a beta privada multi-tenant (decisión y riesgo residual en [SECURITY.md](SECURITY.md)). Este documento lista las condiciones pendientes por fase antes de producción pública/SaaS. Ninguna fase habilita SaaS público por sí sola.

## v1.1 — Release Engineering
- [ ] Confirmar licencia definitiva
- [ ] Configurar CI/CD
- [ ] Generar binarios e imágenes versionadas
- [ ] Fijar imágenes por digest
- [ ] Generar SBOM
- [ ] Escanear dependencias y vulnerabilidades
- [ ] Publicar primera release

## v1.2 — Security Hardening
- [ ] Actualizar entorno Podman de laboratorio
- [ ] Validar gVisor rootless
- [ ] Verificar cuotas después de reinicios
- [ ] Auditar aislamiento de snapshots y caché
- [ ] Revisar autenticación y rotación de tokens
- [ ] Realizar auditoría independiente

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
