# R3 — NoNewPrivileges del Worker (SBXR-03)

**Estado:** implementado en código (Opción B), **pendiente de validación en VM 140 y en el Worker**. Sin commits ni despliegue.

## 1. Hallazgo

- El repo declara `NoNewPrivileges=yes` en `deploy/systemd/latex-sandbox-runner@.service`.
- CP-001 documenta una excepción `NoNewPrivileges=no` en la unidad desplegada en el host: causa raíz `newuidmap: Operation not permitted`.
- El playbook configuraba `/etc/subuid` y `/etc/subgid` (`latex:100000:65536`). Con rangos, Podman rootless invoca `newuidmap`/`newgidmap` (setuid); con `NoNewPrivileges=yes` el setuid no eleva y el mapeo falla.
- Resultado: deriva repo↔host y frontera de privilegios debilitada en el Worker.

## 2. Opciones y decisión

| Opción | Descripción | Decisión |
|---|---|---|
| A | Mantener `NoNewPrivileges=no` y compensar con hardening | **Fallback** con aceptación escrita (`deploy/systemd/10-r3-option-a.conf.example`) |
| B | Eliminar la necesidad de setuid: mapeo de un solo UID de Podman rootless (≥4.3) sin rangos subuid; mantener `NoNewPrivileges=yes` | **Elegida** |
| C | Podman en servicio de usuario distinto | No elegida: no elimina la herencia de NNP y añade complejidad |

Motivo de B: mantiene la frontera del unit y elimina el uso de binarios setuid desde el proceso del Runner. Podman ≥4.3 puede operar sin rangos subuid usando un mapeo de un solo UID; el laboratorio ya usa Podman 4.9.3.

## 3. Cambios en esta rama

| Archivo | Cambio |
|---|---|
| `deploy/systemd/latex-sandbox-runner@.service` | Mantiene `NoNewPrivileges=yes`; añade `CapabilityBoundingSet=`, `AmbientCapabilities=`, `UMask=0077`, `ProtectSystem=full`, `ProtectKernelTunables/Modules/ControlGroups/Clock/Hostname`, `LockPersonality`, `RestrictRealtime`, límites de arranque. Documenta las exclusiones (`ProtectHome`, `PrivateTmp`, `PrivateDevices`, `RestrictNamespaces`). |
| `deploy/ansible/playbook.yml` | Nueva var `runner_single_uid: true`: elimina líneas del usuario en `/etc/subuid` y `/etc/subgid` (Opción B) o las crea (Opción A). Tarea final que **falla si la unidad desplegada no reporta `NoNewPrivileges=yes`**. |
| `deploy/systemd/verify-r3.sh` | Verificación de solo lectura: unidad, NNP de systemd y del proceso, CapEff, rangos subuid, versión de Podman, helpers setuid, `uid_map`, `systemd-analyze security`, comprobación opcional en contenedor. |
| `deploy/systemd/10-r3-option-a.conf.example` | Drop-in de fallback con obligaciones y rollback. |

### Por qué B debería funcionar

Con un solo UID, Podman escribe el `uid_map` del usuario directamente; no necesita `newuidmap`. El contenedor ya se ejecuta con `--user <uid>:<gid>` y `--userns=keep-id`, por lo que el UID del host coincide con el del contenedor y los artefactos de `/output` conservan propietario. El UID 0 del contenedor queda sin mapear, lo cual es aceptable porque el job corre como usuario no root.

### Riesgos y límites de B

- Si Podman <4.3 o una configuración fuerza rangos, el arranque del contenedor fallará; en ese caso **no** relajar NNP automáticamente: aplicar A con aceptación.
- Algunas imágenes o volúmenes pueden asumir UID 0; validar compilación real, SyncTeX y propiedad de artefactos.
- El storage rootless (`~/.local/share/containers`) puede requerir `fuse-overlayfs`; `PrivateDevices=yes` sigue excluido por `/dev/fuse`.
- Un solo UID no equivale a aislamiento por VM (riesgo permanente del modelo, ver `SECURITY.md`).

## 4. Plan de validación (VM 140 primero; Worker solo con autorización específica)

1. **Baseline**: `podman --version`, `systemctl show latex-sandbox-runner@latex-api -p NoNewPrivileges`, `/proc/<pid>/status`, `grep latex /etc/subuid /etc/subgid`.
2. **Aplicar B en la VM**: desplegar unidad + playbook con `runner_single_uid: true`; confirmar que no quedan rangos y que `podman info` funciona como `latex`.
3. **Arranque**: servicio `active`, sin bucle; `systemctl show -p NoNewPrivileges` = `yes`; `NoNewPrivs: 1` en `/proc/<MainPID>/status`; `CapEff: 0`.
4. **Contenedor**: `RUN_CONTAINER_CHECK=1 sh deploy/systemd/verify-r3.sh latex-sandbox-runner@latex-api latex <imagen>` → `NoNewPrivs: 1`, `CapEff: 0000000000000000`, `Uid` = 1000 dentro.
5. **Compilación real**: job con imagen y bibliografía (fixture `bibliography`), PDF correcto, SyncTeX, cancelación y timeout. Verificar propietario de `JobsDir/<tenant>/<id>/artifacts` = usuario del servicio.
6. **Negativas**: intento de escritura fuera de `/output` falla; red `none`; cuota y retención siguen aplicando.
7. **Persistencia**: reinicio de la VM y del servicio; el mapeo se mantiene y los jobs arrancan.
8. **Worker**: repetir 1–7 con autorización; comparar unidad desplegada con el repo (`systemctl cat` vs archivo) y registrar `systemd-analyze security` antes/después.

Evidencia mínima por paso: fecha UTC, host, versión de Podman, salida de `verify-r3.sh`, job ID, código HTTP y estado final.

## 5. Criterios de cierre de R3

- [ ] Opción B validada en VM 140 con compilación real y artefactos con propietario correcto.
- [ ] `NoNewPrivs: 1` y `CapEff: 0` en el proceso del servicio y en el contenedor.
- [ ] Sin rangos subuid/subgid para el usuario del Runner (o excepción A aceptada por escrito).
- [ ] Unidad desplegada en el Worker idéntica al repo; el playbook falla ante deriva.
- [ ] `systemd-analyze security` medido antes/después.
- [ ] Resultado registrado en `ecosystem/editor-lab/security/sandbox-validation-v0.1/REMEDIATION_PLAN.md` y en CP-002.

## 6. Resultados de laboratorio 2026-12-26 (VM 140)

Opción B **FAIL** en compilación real con Podman 4.9.3 y también con Podman 5.4.2 estático
(bundle mgoltzsche/podman-static v5.4.2, crun 1.21): `NoNewPrivileges=yes` + sin rangos
subuid/subgid produce `creating an ID-mapped copy of layer ...: error during chown:
open var/cache/apt/archives/partial: permission denied: exit status 1` con la imagen
`localhost/latex-sandbox-runner:v1.3.3`. Los controles estáticos sí pasaron
(`NoNewPrivs=1`, `CapEff=0`, `uid_map` de un solo UID), pero no cumplen §4.5/§5.
Causa: el mapeo de un solo UID deja UID 0 sin mapear; los directorios root:root dentro
de la imagen requieren chown en la copia ID-mapped, bloqueado por NNP incluso en Podman 5.
Se restauraron rangos, unidad y bundle; evidencia: `ecosystem/checkpoints/CP-002/evidence/20261226-vm140-r3.txt` y `20261226-vm140-r3-podman5.txt`.

**Decisión del propietario (2026-12-26): Opción B — gVisor root-en-VM.** Validada en VM 140 con
`runsc release-20261123.1`, flag opt-in `-gvisor-root`, `NoNewPrivileges=yes`, límites cgroup
aplicados y compilación real exitosa (`ecosystem/checkpoints/CP-002/evidence/20261226-vm140-gvisor.txt`).
Artefactos reproducibles: `deploy/systemd/latex-sandbox-runner-gvisor@.service` y `deploy/gvisor/README.md`.
Pendiente ventana autorizada para migrar VM 131.

## 7. Rollback

- Repo: revertir el commit de R3.
- Host: restaurar la unidad anterior, `systemctl daemon-reload`, reiniciar en ventana. Si se adoptó A, eliminar el drop-in.
- Subuid: reponer las líneas `latex:100000:65536` solo si se vuelve a la Opción A.
