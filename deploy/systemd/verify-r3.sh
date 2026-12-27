#!/bin/sh
# verify-r3.sh — verificación de solo lectura de R3 (NoNewPrivileges del Worker).
#
# Uso:
#   sudo sh deploy/systemd/verify-r3.sh [unidad] [usuario] [imagen]
#   RUN_CONTAINER_CHECK=1 sudo -u latex ... (ver más abajo)
#
# No cambia configuración. Guarda la salida como evidencia.
# Salida 0 = todas las comprobaciones estáticas en PASS.

set -u
unit=${1:-latex-sandbox-runner@latex-api}
user=${2:-latex}
image=${3:-}
fail=0
say() { printf '%s\n' "$*"; }
bad() { say "FAIL: $*"; fail=1; }

say "== Unidad =="
systemctl cat "$unit" 2>/dev/null | sed -n '1,120p' || bad "unidad no encontrada: $unit"

say ""
say "== NoNewPrivileges (systemd) =="
nnp=$(systemctl show "$unit" -p NoNewPrivileges --value 2>/dev/null || echo "?")
say "NoNewPrivileges=$nnp"
[ "$nnp" = "yes" ] || bad "la unidad no tiene NoNewPrivileges=yes"

say ""
say "== Proceso principal =="
pid=$(systemctl show "$unit" -p MainPID --value 2>/dev/null || echo 0)
say "MainPID=$pid"
if [ "${pid:-0}" != "0" ] && [ -r "/proc/$pid/status" ]; then
    awk '/^NoNewPrivs:|^CapEff:|^Uid:/' "/proc/$pid/status"
    nnp_proc=$(awk '/^NoNewPrivs:/{print $2}' "/proc/$pid/status")
    capeff=$(awk '/^CapEff:/{print $2}' "/proc/$pid/status")
    [ "$nnp_proc" = "1" ] || bad "el proceso del servicio no tiene NoNewPrivs=1"
    [ "$capeff" = "0000000000000000" ] || say "AVISO: CapEff=$capeff (esperado 0 para usuario no root)"
else
    say "(servicio no activo: no se puede leer /proc)"
fi

say ""
say "== Rangos subuid/subgid (Opción B: deben estar ausentes) =="
if grep -hE "^${user}:" /etc/subuid /etc/subgid 2>/dev/null; then
    bad "hay rangos subuid/subgid para $user: Podman invocará newuidmap (setuid)"
else
    say "(sin rangos para $user)"
fi

say ""
say "== Podman y helpers setuid =="
podman --version 2>/dev/null || bad "podman no disponible"
for h in newuidmap newgidmap; do
    p=$(command -v "$h" 2>/dev/null || true)
    if [ -n "$p" ]; then getcap "$p" 2>/dev/null || ls -l "$p"; else say "$h: ausente"; fi
done

say ""
say "== Mapeo efectivo del usuario rootless =="
podman unshare cat /proc/self/uid_map 2>/dev/null || say "(podman unshare no disponible)"

say ""
say "== systemd-analyze security (resumen) =="
systemd-analyze security "$unit" --no-pager 2>/dev/null | tail -n 4 || true

if [ "${RUN_CONTAINER_CHECK:-0}" = "1" ] && [ -n "$image" ]; then
    say ""
    say "== Comprobación opcional en contenedor ($image) =="
    podman run --rm --network=none --pull=never \
        --security-opt=no-new-privileges --user "$(id -u):$(id -g)" "$image" \
        sh -c 'grep -E "^(NoNewPrivs|CapEff|Uid):" /proc/self/status' \
        || bad "no se pudo ejecutar la comprobación en contenedor"
fi

say ""
if [ "$fail" -eq 0 ]; then say "RESULTADO: PASS (estático)"; else say "RESULTADO: FAIL"; fi
say "Nota: PASS estático no demuestra compilación correcta; ejecutar el smoke de R3 en el plan."
exit "$fail"
