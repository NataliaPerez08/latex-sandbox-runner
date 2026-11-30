# Arquitectura de la beta en Proxmox

## Topología propuesta

```text
Participantes -> HTTPS beta.<dominio> -> Cloudflare Access
                                            |
                                   túnel NUEVO latex-beta
                                            |
Nodo A / VM KVM latex-app: Aldine (loopback 127.0.0.1:8080)
                             datos Git/BD + adaptador
                        ^ túnel SSH autenticado (cforigin, clave restringida)
                        |
CT 201 (Nodo A): pve-tunnel (conector EXISTENTE, dashboard)
                  Public Hostname latexbeta -> http://127.0.0.1:8080 (forward SSH al loopback de la VM)
                                            |
                          red beta privada, TLS verificado + token
                                            v
Nodo B / VM KVM latex-worker: Runner v1.3 / Podman rootless
                         sandbox nuevo por trabajo; cache acotada

Gestión Proxmox/SSH: red administrativa separada (no vía túnel beta)
Túneles preexistentes: sin cambios, en sus ubicaciones actuales
Backup: cifrado, fuera de los dos nodos y de la vivienda
```

**Decisión del operador (2026-11-30):** no se crea túnel dedicado; la beta se publica como Public Hostname del túnel existente `pve-tunnel` (gestionado por dashboard). Riesgo residual aceptado: credenciales y conector compartidos con servicios existentes; la entrada de ruta es independiente y su rollback es eliminarla del dashboard. El origen Aldine permanece loopback-only en la VM: el conector lo alcanza por túnel SSH autenticado (usuario `cforigin` sin shell, clave restringida con `from=` y `permitopen=127.0.0.1:8080`, ruta estática y excepciones de firewall estrechas en el nodo). Reutilizamos cuenta, zona DNS y conocimientos de Cloudflare; no reutilizamos credenciales ni reemplazamos el proceso de conectores existentes.

## Dimensionamiento provisional

| Recurso | VM app | VM worker |
| --- | --- | --- |
| CPU | 2–4 vCPU | 4 vCPU |
| RAM | 4–8 GiB | 4–8 GiB |
| Disco | 60–80 GiB | 80–120 GiB |
| SO | Ubuntu Server 24.04 LTS propuesto | Igual, verificar compatibilidad runtime |

No reservar recursos hasta comprobar capacidad y carga actuales. Evitar sobreasignación agresiva de RAM; dejar margen para hipervisor y VMs existentes. Ajustar concurrencia del worker a RAM disponible y límites efectivos medidos. Si no caben dos VMs, reducir alcance o ampliar recursos, no fusionar worker con hipervisor.

## Red

Asignar IPs privadas sin colisiones. VLAN o separación equivalente verificable entre gestión, beta y LAN doméstica. Respuestas stateful permitidas, nuevas conexiones worker->app/gestión/LAN denegadas. App->worker solo puerto privado con TLS y autenticación. Sandbox sin red. Cloudflared->Cloudflare solo destinos/puertos requeridos. IPv4 e IPv6 cubiertos. No port forwarding, UPnP ni exposición de SSH/API. DNS y NTP controlados. Si no existe red segregable, bloquear lanzamiento hasta diseñar separación compatible con SECURITY.md.

## Límites y compatibilidad

Una instancia de Aldine = un tenant inicial; permisos de proyectos los aplica Aldine. Una sola réplica Runner hasta validar coordinación de cuotas; dos trabajos globales y cinco invitados como propuesta. Los límites de carga, tamaños, retención y timeout deben verificarse con el código actual y con Cloudflare. No HA, no Ceph, no cambios de quorum. La VM no equivale a una auditoría independiente de sandbox. Véase SECURITY.md.
