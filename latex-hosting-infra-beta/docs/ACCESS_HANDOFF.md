# Handoff — accesos e inventario inicial

Objetivo: recibir información suficiente para preparar comandos y playbooks sin compartir secretos. Este chat no constituye una sesión SSH, VPN ni acceso a la LAN del operador; no presupone capacidad para iniciar sesión en Proxmox o Cloudflare. El operador ejecuta comandos localmente y devuelve resultados redactados. Una integración o entorno de ejecución autorizado, si se habilita después, requiere validación y permisos independientes.

## 1. Información que puede compartirse por chat

- Nombre de cada nodo y versión de Proxmox; si son clúster, estado de quorum.
- Modelo CPU, hilos, RAM total/libre, storage disponible (tipo, ID, capacidad libre), VM/CT existentes y sus IDs; anonimizar nombres ajenos a la beta.
- Bridges, VLANs disponibles, red beta propuesta, puerta de enlace, DNS y red de gestión. IP privadas y nombres de host si resultan necesarios; no hace falta IP pública.
- Dónde se ejecuta hoy `cloudflared` (VM, contenedor, host separado), versión, modo remoto/local, nombres de túneles y estado general. Indicar si el dominio ya utiliza Access y si existe un hostname beta libre.
- URL de repositorio del Runner y Aldine, SHA completo, forma de obtener artefactos, instrucciones de despliegue, README/SECURITY/MANUAL_TESTS y archivos de configuración de ejemplo sin secretos.
- Disponibilidad de SMTP, backup externo, espacio y ventana de cambios. No compartir listas de correos de terceros innecesariamente.

## 2. Diagnóstico de solo lectura

Ejecutar en consola o SSH de **cada nodo** con la cuenta administrativa propia. No instalar paquetes ni cambiar nada en esta etapa. Si un comando no existe o requiere permisos, indicar el error; no elevar permisos innecesariamente. Alternativa: `tools/discovery.sh` del propio directorio ejecuta la lista completa de solo lectura y recuerda la plantilla de respuesta; revisar y redactar la salida antes de compartirla.

```bash
hostname -s
pveversion
lscpu | grep -E '^(CPU\(s\)|Model name|Thread\(s\) per core|Core\(s\) per socket|Socket\(s\)):'
free -h
pvesm status
lsblk -o NAME,SIZE,TYPE,FSTYPE,MOUNTPOINTS
qm list
pct list
ip -br link
ip -br address
bridge vlan show
ip route show
pvecm status
```

Si no es clúster, `pvecm status` puede fallar; registrar el hecho. Redactar datos no necesarios, direcciones públicas, nombres de usuarios/servicios privados. Para firewall indicar modo/backend y reglas relevantes, no volcar toda la configuración sin revisar. No pegar `pveum` tokens, `qm config` sin redactar (puede incluir secretos), dumps de `/etc/pve/priv`, ni claves SSH.

En el equipo actual del conector, únicamente:

```bash
cloudflared --version
systemctl is-active cloudflared
```

Si está en contenedor, indicar runtime y estado desde su consola, sin listar argumentos ni variables de entorno. Evitar `ps aux`, `systemctl cat`, `docker inspect` o logs completos de cloudflared: pueden revelar el token. En el panel Cloudflare revisar los túneles y hostnames; compartir solo estado y nombres necesarios, nunca el comando de instalación con token.

## 3. Acceso durante implementación

| Sistema | Acceso del operador | Principio |
| --- | --- | --- |
| Proxmox | Consola local o panel de gestión HTTPS | Cuenta nominativa, MFA, no publicar 8006 |
| SSH VM | Llave pública autorizada, usuario dedicado | Llave privada permanece en estación del operador |
| API Proxmox (si se automatiza) | Token separado y privilegios mínimos para VMs de beta | Crear después de aprobar recursos; guardar fuera del repo |
| Cloudflare | Panel con MFA y permisos limitados | Operador crea túnel y Access; token solo en VM app |
| Runner | Token de servicio dedicado al tenant de Aldine | Inyectar por fichero protegido localmente |
| Repositorios | Checkout local o credencial de lectura | No compartir PAT ni claves en chat |

No enviar passwords de root, tokens de Cloudflare/Proxmox/Runner, códigos MFA, archivos de credenciales, claves privadas ni secretos de SMTP. En caso de exposición, revocar y rotar. No abrir SSH, API Proxmox o acceso administrativo a Internet para permitir asistencia. Para automatización, usar Ansible desde una máquina que ya alcance la LAN; almacenar secretos con Ansible Vault o equivalente (la clave de Vault queda local).

## 4. Plantilla de respuesta corta

```text
Nodo A: nombre / versión / CPU / RAM total y libre / storage libre
Nodo B: nombre / versión / CPU / RAM total y libre / storage libre
Clúster y quorum: sí/no/estado
VMs/CT existentes: IDs y consumo relevante
Red: bridges / VLAN sí-no / segmento beta disponible
Cloudflare: ubicación de cloudflared / modo / túneles existentes
Dominio y hostname deseado: ...
Runner: URL o ZIP actualizado / SHA completo
Aldine: SHA / instrucciones adaptador disponibles
Backups/SMTP: disponible o pendiente
```

Aprobar explícitamente VMIDs, recursos, reglas de red y ventana de cambios antes de aplicar. Si falta información, marcar pendiente en `inventory/beta.example.yml`.
