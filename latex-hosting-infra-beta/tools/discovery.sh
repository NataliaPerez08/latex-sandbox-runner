#!/usr/bin/env bash
# Diagnóstico de SOLO LECTURA para el handoff (ACCESS_HANDOFF.md §2).
# Ejecutar en CADA nodo Proxmox y en el host del conector cloudflared.
# No instala nada ni cambia nada. Salida pensada para pegar al chat DESPUÉS
# de redactar: IPs públicas, nombres de usuarios/servicios ajenos a la beta.
# ponytail: sin redacción automática — decidir qué es sensible requiere al operador.
set -u

if command -v pveversion >/dev/null 2>&1; then
  echo "== Nodo =="
  hostname -s
  pveversion
  echo "== CPU =="
  lscpu | grep -E '^(CPU\(s\)|Model name|Thread\(s\) per core|Core\(s\) per socket|Socket\(s\)):'
  echo "== RAM =="
  free -h
  echo "== Storage =="
  pvesm status
  echo "== Discos =="
  lsblk -o NAME,SIZE,TYPE,FSTYPE,MOUNTPOINTS
  echo "== VMs =="
  qm list
  echo "== CTs =="
  pct list
  echo "== Links =="
  ip -br link
  echo "== IPs (redactar públicas) =="
  ip -br address
  echo "== VLANs =="
  bridge vlan show
  echo "== Rutas =="
  ip route show
  echo "== Quorum =="
  pvecm status 2>&1 || echo "no clúster / pvecm no disponible"
fi

if command -v cloudflared >/dev/null 2>&1; then
  echo "== Cloudflared (solo versión y estado; NUNCA el token) =="
  cloudflared --version
  systemctl is-active cloudflared 2>/dev/null || echo "no es servicio systemd aquí (contenedor?)"
fi

cat <<'EOF'

== Plantilla de respuesta (ACCESS_HANDOFF.md §4) ==
Nodo A: nombre / versión PVE / CPU / RAM total y libre / storage libre
Nodo B: ídem
Clúster y quorum: sí/no/estado
VMs/CT existentes: IDs y consumo relevante
Red: bridges / VLAN sí-no / segmento beta disponible
Cloudflare: dónde corre cloudflared / modo / túneles existentes
Dominio y hostname deseado: ...
Backups/SMTP: disponible o pendiente
EOF
