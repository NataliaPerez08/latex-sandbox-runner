# Runbook operativo — LaTeX Sandbox Runner

Operación del worker de compilación (beta privada). Despliegue: `deploy/` (Ansible + systemd). Servicios: `latex-sandbox-runner@{latex-api,aldine-adapter,overleaf-adapter}` bajo el usuario `latex` con Podman rootless.

## Despliegue

```bash
ansible-playbook deploy/ansible/playbook.yml -i inventory --extra-vars runner_tokens="$(vault ...)"
```

- El playbook falla si `runner_tokens` no está definido (vaultearlo; es el token-file).
- La imagen se pull-ea por digest (`ghcr.io/nataliaperez08/latex-sandbox-runner@sha256:…`, fijada en las vars). Si el paquete ghcr es privado: `podman login ghcr.io` con PAT antes del despliegue (o hacer público el paquete en la UI de GitHub).

## Operación diaria

- Estado: `systemctl status latex-sandbox-runner@latex-api`; logs: `journalctl -u latex-sandbox-runner@latex-api -f`.
- Métricas: `GET /metrics` con bearer token (`jobs_total{tenant,state}`, `queue_depth`). Reglas de alerta en `deploy/monitoring/alerts.yml` (API caída, cola saturada, ráfaga de fallos, sin éxitos). El scrape necesita el token: `authorization: Bearer …` en el job de Prometheus.

## Recuperación ante fallos

El API es stateless: ante crash o `kill -9`, reiniciar el servicio. Al arrancar, `Recover()` marca los jobs no terminales como `failed` ("interrupted by server restart") y `CollectOrphans()` elimina los contenedores `latex-job-*` huérfanos. Validado end-to-end en MT-19 (kill -9 con job en curso → huérfano → restart → job failed + contenedor recolectado + submit nuevo OK). Las cuotas no filtran slots tras reinicio (`TestQuotaAfterRestart`).

## Rotación de tokens

Regenerar el token-file (0600, el binario lo exige al cargar) y reiniciar el servicio. Sin hot-reload por diseño: el restart es de segundos y los jobs se recuperan.

## Upgrade de imagen

Cambiar `image_digest` en las vars del playbook y re-desplegar. Tras reconstruir la base o los paquetes de la imagen, re-validar MT-15 y MT-17 antes de exponer la imagen a los tenants (política en `SECURITY.md`).

## Backup y restauración

El worker no tiene estado que respaldar: los jobs son efímeros (`-retention`, 24 h por defecto) y un compromiso del worker se resuelve recreando la VM (sin estado persistente, política en `SECURITY.md`). Respaldar únicamente `/etc/latex-sandbox-runner/` (token-file y env files). Los documentos de usuarios viven en Aldine/Overleaf y se respaldan con sus stacks.

## Incidentes

- **Compromiso del worker**: recrear la VM desde el playbook, rotar tokens, revisar `journalctl` del servicio. No hay datos persistentes que preservar.
- **Job colgado**: `DELETE /v1/jobs/{id}` cancela el contenedor real. Si el worker no responde, reiniciar el servicio (la recuperación limpia huérfanos).

## Runtime reforzado (gVisor)

Decisión v1.2 (MT-18g): gVisor rootless ejecuta compiles con podman ≥4.x (`--runtime-flag=ignore-cgroups`) pero no puede aplicar límites cgroup en `release-20261123.1` (escribe controllers en ancestros root-owned; `--rootless` rechazado por `runsc create`). Sin límites no es aceptable para este sandbox: los workers endurecidos usan gVisor root-en-VM (validado en podman root: +38% en doc grande, límites aplicados).
