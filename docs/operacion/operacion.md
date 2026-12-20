# Operación y despliegue

Operación del worker de compilación en beta privada. Fuente canónica: `RUNBOOK.md` del repositorio.

## Servicios

`latex-sandbox-runner@{latex-api,aldine-adapter,overleaf-adapter}` corren bajo el usuario `latex` con Podman rootless, gestionados por systemd. Despliegue automatizado en `deploy/` (Ansible + systemd + alertas).

## Despliegue

```bash
ansible-playbook deploy/ansible/playbook.yml -i inventory \
  --extra-vars runner_tokens="$(vault ...)"
```

- El playbook falla si `runner_tokens` no está definido: es el token-file y debe ir vaulteado.
- La imagen se descarga por digest (`ghcr.io/…/latex-sandbox-runner@sha256:…`, fijada en las vars). Si el paquete es privado: `podman login ghcr.io` con un PAT antes de desplegar.

## Operación diaria

- Estado: `systemctl status latex-sandbox-runner@latex-api`
- Logs: `journalctl -u latex-sandbox-runner@latex-api -f`
- Métricas: `GET /metrics` con bearer token (`jobs_total{tenant,state}`, `queue_depth`).
- Alertas en `deploy/monitoring/alerts.yml`: API caída, cola saturada, ráfaga de fallos, ausencia de éxitos. El scrape de Prometheus necesita `authorization: Bearer …`.

## Recuperación ante fallos

La API no guarda estado que no pueda recomponer: ante crash o `kill -9`, reiniciar el servicio.

1. Al arrancar, `Recover()` marca los jobs no terminales como `failed` ("interrupted by server restart").
2. `CollectOrphans()` elimina los contenedores `latex-job-*` huérfanos.
3. Las cuotas no filtran slots tras reinicio (`TestQuotaAfterRestart`).

Validado E2E en MT-19: kill -9 con job en curso → huérfano → restart → job `failed` + contenedor recolectado + submit nuevo OK.

## Rotación de tokens

Regenerar el token-file (`0600`; el binario lo exige al cargar) y reiniciar el servicio. No hay hot-reload por diseño: el reinicio dura segundos y los jobs se recuperan.

## Upgrade de imagen

Cambiar `image_digest` en las vars del playbook y re-desplegar. Tras reconstruir la base o los paquetes de la imagen, **re-validar MT-15 y MT-17** antes de exponerla a los tenants.

## Backup y restauración

El worker no tiene estado que respaldar: los jobs son efímeros (`-retention`, 24 h por defecto) y un compromiso se resuelve recreando la VM. Respaldar solo `/etc/latex-sandbox-runner/` (token-file y env files). Los documentos de usuarios viven en Aldine/Overleaf y se respaldan con sus stacks.

## Incidentes

| Situación | Acción |
| --- | --- |
| Compromiso del worker | Recrear la VM desde el playbook, rotar tokens, revisar `journalctl` del servicio. |
| Job colgado | `DELETE /v1/jobs/{id}` cancela el contenedor real. Si el worker no responde, reiniciar el servicio. |

## Runtime reforzado

Decisión v1.2: gVisor rootless ejecuta compiles con podman ≥4.x (`--runtime-flag=ignore-cgroups`) pero no aplica límites cgroup en `release-20261123.1`. Sin límites no es aceptable: los workers endurecidos usan **gVisor root-en-VM** (validado en podman root: +38 % en documento grande, límites aplicados).
