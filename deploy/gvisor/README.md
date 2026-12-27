# gVisor root-en-VM (SBXR-03 Opción B)

> Validado en VM 140 (Ubuntu 24.04, Podman 4.9.3 root, `runsc release-20261123.1`) el 2026-12-26.
> **No desplegar en VM 131 sin ventana autorizada.** Evidencia: `ecosystem/checkpoints/CP-002/evidence/20261226-vm140-gvisor.txt`.

## Por qué
R3 Opción B (`NoNewPrivileges=yes` + Podman rootless sin subuid) falló con Podman 4.9.3 y 5.4.2 (`chown ... permission denied` sobre capas con directorios `root:root`). El runtime reforzado root-en-VM con gVisor elimina la dependencia de `newuidmap` setuid, mantiene `NoNewPrivileges=yes` en el servicio y aplica límites cgroup (`cpu.max`, `memory.max`, `pids.max`) verificados en host.

## Componentes
- `runsc` y `gvisor-bin/` de `gvisor/gvisor` `release-20261123.1` (`gvisor-x86_64.tar.zstd`, SHA256 del artefacto verificado contra `SHA256SUMS` oficial; `runsc` SHA256 `540c5824b3df0786a7a12ce06c9c9b0e05447a4543bcd859dd6b34bf67b218fb`). Instalar en `/usr/local/bin/runsc` y `/usr/local/bin/gvisor-bin/` (`root:root`, `0755`).
- `/etc/containers/containers.conf.d/99-runsc.conf`: `[engine]` / `runtime = "runsc"`.
- Binario del Runner compilado desde este repo con el flag opt-in `-gvisor-root`:
  `go build -buildvcs=false -o /usr/local/bin/latex-api ./cmd/latex-api`.
  Sin el flag, el API **rechaza** ejecutarse como root (`Preflight`) y en modo gVisor verifica `runtime=runsc` y cgroups v2, además de fijar `--runtime=runsc` en cada `podman run` (sin fallback silencioso a runc).
- `deploy/systemd/latex-sandbox-runner-gvisor@.service`: unidad root-en-VM. `AmbientCapabilities=CAP_SETUID CAP_SETGID` (necesarias para `uid_map`); **no** fijar `CapabilityBoundingSet=` vacío ni `ProtectControlGroups=yes` (bloquean a Podman root/runsc).

## Validación (laboratorio)
1. `runsc --version` → `release-20261123.1`.
2. `podman info --format '{{.Host.OCIRuntime.Name}} {{.Host.Security.Rootless}}'` → `runsc false`.
3. `systemctl show latex-sandbox-runner@latex-api -p NoNewPrivileges` → `yes`; `NoNewPrivs: 1` en `/proc/<MainPID>/status`.
4. Compilación real vía API → `succeeded`, `output.pdf` con `%PDF-`.
5. Límites en host para un contenedor de prueba (`--cpus=1 --memory=1g --pids-limit=128`): `cpu.max=100000 100000`, `memory.max=1073741824`, `pids.max=128`.
6. Negativas: `/metrics` 401 sin token y 403 con token de tenant; job inexistente 404; sin contenedores huérfanos.
7. Persistencia: reinicio del servicio mantiene NNP=yes y runsc.

## Rollback
Detener la unidad gVisor, retirar `99-runsc.conf` y `gvisor-bin/`/`runsc`, y restaurar la unidad rootless con la excepción A (`deploy/systemd/10-r3-option-a.conf.example`) o la configuración anterior. No mezclar ambos modos en el mismo host.

## Riesgo residual
Root-en-VM: un compromiso del daemon/root del Worker implica root dentro de la VM dedicada, mitigado por gVisor en cada job, sin datos persistentes de usuario en el Worker y firewall host-only. Auditoría independiente sigue siendo condición para SaaS público (`SECURITY.md`).
