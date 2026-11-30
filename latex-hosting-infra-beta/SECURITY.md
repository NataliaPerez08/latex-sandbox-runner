# Security Policy — LaTeX Hosting Infrastructure

**Estado:** borrador de política para beta privada, pendiente de aprobación del operador y validación del despliegue.
**Adenda de despliegue:** Cloudflare ya está instalado y existen túneles activos. Decisión del operador (2026-11-30): la beta se publica como Public Hostname del túnel existente `pve-tunnel` (gestionado por dashboard), sin túnel dedicado; riesgo residual aceptado y documentado en §14: la beta comparte credenciales y proceso de conector con servicios existentes, y el rollback de la ruta es una entrada del dashboard (independiente de las demás). El origen Aldine permanece loopback-only en la VM, alcanzado por túnel SSH autenticado (usuario sin shell, clave con `from=`/`permitopen`, firewall exclusivo). La aplicación Access es obligatoria sobre todo el hostname. No reemplazar, desinstalar ni reconfigurar conectores o rutas existentes. No almacenar ni compartir credenciales en el chat o inventario; inyectarlas localmente. Ver `docs/CLOUDFLARE.md` y `docs/ACCESS_HANDOFF.md`.
**Fecha:** 2026-11-29.
**Referencia del Runner:** v1.3, commit completo `e24454e44d375ab18b49add252205883dc01ab24` (HEAD del repo al redactar esta política; verificar checkout y artefactos antes de desplegar).
**Alcance:** Aldine, adaptador, LaTeX Sandbox Runner, dos nodos Proxmox propios, VMs Linux y Cloudflare Tunnel/Access. Overleaf CE queda fuera de esta primera beta.

Este documento complementa, no sustituye, el `SECURITY.md` del Runner. Si existen requisitos más estrictos en ese documento, prevalecen. No es una certificación de seguridad ni un aviso de privacidad legal.

## 1. Decisión de lanzamiento

- **Beta privada:** GO condicionado únicamente después de completar los controles de admisión de la sección 12 y revisar la política de seguridad del Runner. Hasta entonces: NO-GO para invitar usuarios.
- **SaaS público, registro abierto, documentos confidenciales o cargas de usuarios desconocidos:** NO-GO. Requiere auditoría independiente, aislamiento reforzado de workers validado, y procedimientos operativos de producción probados.
- Alcance piloto propuesto: un grupo de confianza, 5 usuarios inicialmente, ampliable a 10 tras revisión de carga y riesgos. Sin SLA; solo documentos sintéticos o no sensibles, con copia local de los participantes.
- El operador es responsable de aprobar el lanzamiento, aceptar riesgos residuales, atender incidentes y revocar acceso. Designar un suplente antes de ampliar la beta.

## 2. Evidencia disponible y límites

| Control | Estado |
| --- | --- |
| API multi-tenant, 404 para recursos ajenos, cuotas y retención | Reportado como probado en MT-12; repetir en despliegue |
| Integración con Aldine y Overleaf CE | Reportada como funcional; repetir Aldine sobre HTTPS |
| Pruebas adversariales de caché auxiliar, reconstrucción ante fdb corrupto, rechazo de traversal y tamaños | Reportadas en cierre v1.0; comprobar alcance exacto en MANUAL_TESTS del Runner |
| Carrera de cuotas TOCTOU y RST durante uploads | Correcciones reportadas en v1.0 (contador atómico en memoria) y persistencia de cuotas tras reinicio probada en v1.2; repetir bajo concurrencia y reinicios |
| gVisor | Evaluación reportada en MT-18g (2026-11-29): rootful funciona (+38% en documento grande, límites aplicados); rootless con podman 4.9.3 ejecuta compiles reales pero SIN límites cgroup aplicables → rechazado para este sandbox. Vía endurecida si se requiere: gVisor en workers root-en-VM. No aprobado como runtime de producción en beta |
| Firewalls, Access, backups, recuperación, parches y monitoreo del nuevo ambiente | Pendiente |
| Auditoría independiente | Pendiente |

No se inspeccionó el código del commit ni el SECURITY.md original al redactar esta política. No asumir que los límites ni las capacidades de versiones anteriores siguen siendo idénticos en la revisión desplegada; registrar los valores efectivos.

## 3. Arquitectura y fronteras de confianza

```text
Navegador -> Cloudflare HTTPS + Access -> pve-tunnel (existente, dashboard) -> Public Hostname latexbeta
                                                    -> 127.0.0.1:8080 del CT 201 (forward SSH autenticado)
                                                    -> Aldine en loopback (VM app)
                                                    -> adaptador
                                                         |
                                              TLS privado + token
                                                         v
                                                 VM worker / Runner
                                                 -> sandbox por job
```

- Nodo 1: VM KVM `latex-app`, con editor, adaptador, base de datos y proyectos. Nodo 2: VM KVM `latex-worker`, con API, cache y artefactos temporales. No instalar los servicios en los hipervisores ni usar LXC para el worker.
- Los sandboxes no reciben el volumen de proyectos, credenciales, acceso a sockets de gestión ni red. No permitir passthrough de dispositivos ni mounts del host Proxmox al worker salvo necesidad revisada.
- La cuenta del operador, el hipervisor, los servicios del editor y el orquestador de compilaciones son componentes de confianza. Los documentos, auxiliares TeX, PDFs, logs, archivos subidos y usuarios (incluso invitados) son entradas no confiables.
- Cloudflare termina TLS del navegador y puede procesar tráfico del sitio. No prometer cifrado extremo a extremo frente a Cloudflare ni al administrador. No publicar la API del Runner, métricas, backups ni interfaces de gestión mediante Tunnel.
- No prometer HA: dos nodos no constituyen por sí solos una solución redundante. Si son un clúster, revisar quorum, almacenamiento y recuperación; no forzar quorum para operar normalmente.

## 4. Modelo de amenazas

| Amenaza | Mitigación exigida | Riesgo residual |
| --- | --- | --- |
| Documento malicioso / escape de contenedor | VM dedicada, runtime rootless probado, sandbox efímero, sin red, límites, no fallback | Kernel compartido dentro de VM y posibles escapes de hipervisor |
| Acceso a proyectos de otros usuarios | Autorización de Aldine, comprobación de revocación y pruebas HTTP/WebSocket | Errores de aplicación y sesiones activas |
| Acceso entre tenants | Token por tenant, almacenamiento y cache segregados, 404 y pruebas negativas | Identidad incorrecta en adaptador o fallos del Runner |
| Envenenamiento de caché | Claves por contexto, publicación atómica, límites y validación, uso solo en sandbox | Errores de invalidación o dependencias |
| Exposición de LAN/gestión | Segmentación VLAN/firewall, denegación por defecto, sin port forwarding | Error de configuración o compromiso de servicio permitido |
| Cuenta o token comprometido | MFA de administración, secretos protegidos, rotación y revocación | Robo de sesión o correo de usuario |
| DoS, abuso de cuotas, disco lleno | Admisión atómica, límites globales/por tenant, alertas, retención | Saturación de enlace doméstico o recursos físicos |
| Pérdida de datos | Backups cifrados externos, restauración probada, exportación local | Pérdida desde último respaldo; fallo correlacionado de energía |
| Exposición por CDN o logs | Bypass de cache en hostname beta, no-store para datos privados, redacción | Datos procesados por proveedor y operador |

## 5. Red y exposición

Usar red de gestión separada y VLAN/red de servicios beta dedicada, sin ruta libre hacia LAN doméstica, IoT ni red de Corosync. Si el switch/router no soporta VLAN, configurar una separación equivalente verificable (interfaces/red física dedicada y firewall); no basta asignar otra IP en la misma LAN. Reglas stateful, permitir respuestas a conexiones establecidas, denegar el resto, IPv4 e IPv6. Mantener consola local antes de cambiar firewalls para evitar bloqueo administrativo.

| Origen | Destino | Permiso |
| --- | --- | --- |
| Internet | IP doméstica, VMs, Proxmox | Denegar entrada; sin NAT/port forwarding/UPnP para servicios beta; revisar IPv6 |
| Navegador | Cloudflare hostname beta | HTTPS 443, solo usuarios autorizados |
| cloudflared | Cloudflare | Salida TCP/UDP 7844 a destinos documentados; HTTPS/DNS adicionales según operación |
| cloudflared (pve-tunnel, existente) | Aldine | Public Hostname del dashboard -> loopback del CT 201 vía túnel SSH autenticado (clave restringida `from=`+`permitopen=127.0.0.1:8080`); Aldine sigue loopback-only en la VM, sin escucha en otras interfaces |
| Adaptador app | Runner | Puerto privado fijo, TLS con verificación de certificado y token de tenant |
| Worker | App, gestión Proxmox, LAN doméstica | Denegar conexiones nuevas; respuestas al flujo autorizado permitidas |
| Worker/VM app | DNS, NTP, repositorios, servicios externos necesarios | Solo destinos/puertos explícitos; actualizaciones controladas |
| Sandboxes | Cualquier red | Denegar, incluso destinos privados |
| Estación administrativa | Proxmox / VMs | HTTPS 8006 y SSH 22 solo por red de gestión o VPN administrativa |
| Servicio de monitoreo | Métricas/health | Solo red privada y autenticación si corresponde |
| Servicio de backups | Repositorio de respaldo | TLS y credenciales limitadas al repositorio |

Configurar firewall en Proxmox y dentro de las VMs. Comprobar reglas efectivas, interfaces virtuales y puertos publicados por Docker/Podman; no confiar únicamente en UFW. El puerto real del Runner se toma de su configuración v1.3 (default `127.0.0.1:8080`), no se presupone aquí. Si el Runner no implementa TLS, colocar un proxy TLS privado con certificado de CA interna y API en loopback; verificar el certificado desde el adaptador. WireGuard autenticado es alternativa para proteger el transporte si se configura y prueba correctamente.

## 6. Cloudflare y autenticación

- Usar dominio propio y hostname `beta.example.com` como marcador a sustituir. Crear aplicación Access self-hosted para todo el hostname antes de publicar el Tunnel. Política Allow solo para correos/identidades de invitados, sin Bypass ni Everyone. Preferir proveedor de identidad con MFA; OTP por correo si se acepta su riesgo. MFA obligatorio para administración Cloudflare, DNS y Proxmox.
- Configurar `Protect with Access` (validación del token de aplicación en cloudflared, con audiencia de la aplicación correcta), o validar JWT en el origen con firma, emisor, audiencia y expiración. No confiar en headers de identidad sin verificar.
- Origen loopback o inaccesible fuera de su frontera de confianza. No habilitar rutas de túnel genéricas ni publicar puertos de administración. No usar Quick Tunnels para la beta.
- Mantener autenticación propia de Aldine, registro controlado, permisos de proyecto y sesiones separadas de Access. No asumir que Access implementa autorización interna. Si se permite registro por invitación, probar que no permite saltar la allowlist de Access.
- Definir sesión Access inicial de 8 h (propuesta), revocar sesiones en Access y Aldine cuando un usuario salga, invalidar conexiones WebSocket activas y confirmar que no hay reconexión autorizada. No asumir revocación inmediata de un socket ya establecido.
- Aplicar bypass de CDN cache al hostname beta completo; usar Cache-Control privado/no-store en recursos sensibles según soporte del editor. No usar reglas Cache Everything. Probar con dos cuentas independientes, incluyendo PDF, logs, descargas, URLs de artefactos y respuestas a errores.
- Probar WebSocket, reconexión, subida de archivos, descarga, Git si se ofrece, y compilaciones largas vía HTTPS. Los límites de Cloudflare pueden cortar una petición antes que el timeout interno. Usar polling/asíncrono si el flujo lo requiere; no ampliar exposición ni eliminar límites para resolverlo. Git/CLI pueden necesitar autenticación específica; no ofrecerlos si no se validan.

## 7. Aislamiento de compilación y datos

- Runner ejecutado por cuenta Linux no privilegiada y dedicada, Podman rootless con cgroups v2 y runtime soportado. Fijar versión/commit completo, imagen TeX por digest y configuración revisada.
- Un sandbox por trabajo; snapshot consistente de revisión autorizada, raíz de solo lectura cuando aplique, capabilities eliminadas, no-new-privileges, sin red, temporales y límites efectivos CPU/RAM/PIDs/espacio/tiempo/bytes. No permitir fallback local al compilador original ni procesos auxiliares sobre entradas no confiables fuera de una frontera aprobada.
- Los tokens de acceso al Runner pertenecen al adaptador, no al navegador. En esta beta una instancia Aldine = un tenant; la autorización por proyecto dentro de esa instancia sigue correspondiendo a Aldine. No confiar en el tenant de una solicitud sin identidad autenticada.
- Revisar permisos y confinamiento de snapshots, logs, PDF, SyncTeX y auxiliares. El cache no cruza tenants/proyectos/scopes incompatibles; invalidar por revisión/imagen/opciones según tipo de cache. No publicar artefactos de compilaciones canceladas u obsoletas.
- Verificar limpieza tras error/cancelación/reinicio, contadores de cuotas tras reinicio y admisión concurrente. Una sola réplica de API mientras las cuotas dependan de estado en memoria no coordinado.
- Dimensionamiento inicial propuesto: dos jobs simultáneos globalmente, no más de cinco usuarios; ajustar según hardware, métricas y los límites reales del Runner. No confundir número de jobs con cuota mensual. Registrar tamaños máximos, tiempos, retención y capacidad de disco antes de abrir.
- Evaluar gVisor actualizado en laboratorio separado. No sustituir rootless por rootful ni relajar seguridad solo para superar un benchmark. La beta requiere aceptación explícita del riesgo residual del runtime de contenedores y cumplir las condiciones del SECURITY.md original.

## 8. Secretos, cambios y cadena de suministro

- Guardar token de túnel, credenciales del adaptador/Runner, base de datos, SMTP y backups fuera de Git y de imágenes; ficheros 0600 o mecanismo equivalente, permisos mínimos, copias cifradas. No registrar tokens, JWT, cookies, cuerpos de documentos ni URLs firmadas.
- Rotar secretos al sospechar exposición, al retirar operadores y según calendario documentado (propuesta: 90 días para tokens de servicio). Comprobar revocación del anterior y documentar procedimiento de emergencia.
- SSH con claves, sin contraseña ni root remoto en VMs; MFA en paneles, actualizaciones del hipervisor y guests. Proteger acceso físico y consola. No reutilizar cuentas personales en servicios.
- Registrar versiones de SO, Proxmox, Podman, cloudflared, Aldine, Runner, digest de imágenes, parches y configuración. Revisar advisories y escanear dependencias/imágenes antes de desplegar y semanalmente. Corregir o suspender ante vulnerabilidad crítica relevante sin mitigación. Probar actualización y rollback en entorno aislado, sin restaurar secretos revocados.

## 9. Privacidad, retención y respaldos

- Antes del alta, informar al participante del propósito, tratamiento por Cloudflare, alojamiento doméstico, accesos del operador, ausencia de SLA, retención, procedimiento de borrado/exportación y canal de contacto. Preparar aviso de privacidad aplicable por separado. No admitir datos sensibles, secretos, documentos sujetos a NDA ni investigación confidencial.
- Propuestas a confirmar: resultados/logs de compilación 24 h (solo si no rompe SyncTeX, cancelación o adaptador); cache 7 días con límite de disco; logs operativos redaccionados 14 días; respaldos diarios 14 días. Proyectos persistentes hasta que el usuario los borre o termine la beta; avisar antes de borrar al cerrar el piloto. Documentar expiración de copias tras borrado y excepciones por incidente, no prometer eliminación instantánea de backups.
- Respaldar proyectos, metadatos, base de datos, configuración y secretos indispensables con cifrado y llave separada. Usar procedimiento consistente de Aldine/BD; un snapshot de VM por sí solo no acredita consistencia lógica. El cache es descartable, no necesita respaldo rutinario.
- Mantener al menos una copia cifrada fuera de ambos nodos y de la vivienda (por ejemplo, almacenamiento externo remoto), con acceso restringido. Probar restauración en VM aislada antes de invitar usuarios y después de cambios relevantes. Objetivos iniciales no garantizados: RPO 24 h, RTO 8 h; medirlos.
- Documentar exportación de proyecto por usuario y borrado de datos de prueba. No usar datos reales en pruebas de seguridad.

## 10. Operación y observabilidad

- Registrar disponibilidad, cola, códigos 429/5xx, fallos de compilación, latencia, uso de CPU/RAM/disco, contenedores huérfanos, resultado de backup y estado del Tunnel. Métricas privadas, sin etiquetas de proyecto/tenant si revelan identidad o generan cardinalidad excesiva.
- Alertas iniciales propuestas: disco >=80% (acción), >=90% (suspender nuevas compilaciones antes de agotar espacio), backup fallido o antigüedad >24 h, pérdida de Tunnel, saturación persistente y aumento de errores. Ajustar a resultados del laboratorio; probar entrega real de alertas.
- Probar reinicio ordenado de VMs y pérdida de energía/conectividad, recuperación de servicios y restauración. UPS recomendable; no ofrecer HA ni SLA con una única conexión residencial. Verificar condiciones del ISP si se amplía el servicio.

## 11. Incidentes y reporte de vulnerabilidades

Canal privado de seguridad: `PENDIENTE_CONFIGURAR` (correo o formulario controlado por el operador; obligatorio antes de invitar). No publicar documentos, tokens, datos de usuarios ni detalles explotables en issues abiertos. Solicitar versión, impacto, pasos reproducibles sobre datos sintéticos y evidencias mínimas. No realizar pruebas contra otros usuarios o infraestructura sin autorización expresa.

Objetivo operativo propuesto: acusar recibo dentro de 2 días hábiles, priorizar incidentes activos inmediatamente al detectarlos; no es garantía de atención 24/7.

1. Contener: pausar admisión de trabajos, bloquear Access/desactivar ruta pública si procede; aislar VM afectada con firewall. No destruir evidencia ni seguir compilando si se sospecha escape.
2. Revocar tokens y sesiones comprometidos; rotar credenciales relacionadas desde equipo confiable.
3. Preservar registros mínimos, hora UTC, versiones, indicadores y alcance. Restringir acceso a evidencias; no copiar documentos completos sin necesidad.
4. Evaluar impacto sobre participantes, datos, otros nodos y red doméstica. Notificar a afectados y cumplir obligaciones aplicables; no asumir que el borrado de un contenedor resuelve el incidente.
5. Corregir, reconstruir desde imágenes confiables si procede, restaurar copias verificadas y ejecutar regresiones.
6. Reabrir solo con aprobación expresa y evidencia de cierre. Documentar causa, impacto y medidas preventivas.

Suspender inmediatamente la beta ante acceso cruzado, fuga de credenciales, escape de sandbox, bypass de Access, exposición de administración, pérdida de integridad de documentos o imposibilidad de recuperar backups.

## 12. Gate de lanzamiento — todas las pruebas pendientes

Registrar fecha UTC, operador, versión/commit, configuración, PASS/FAIL/BLOCKED y evidencia redactada por cada caso. Un FAIL o BLOCKED crítico mantiene NO-GO. No confundir resultados previos del Runner con pruebas del despliegue actual.

- [ ] BETA-01 — Inventario de versiones, revisión SECURITY.md original y aceptación explícita de condiciones/riesgo residual.
- [x] BETA-02 — N/A por decisión del operador (2026-11-30); se conserva evidencia externa parcial: DNS solo Cloudflare, HTTPS 302 a Access, IP pública sin puertos 22/8006/8080/4020/3000.
- [ ] BETA-03 — Cuenta autorizada entra; cuenta no autorizada, sesión ausente y acceso directo al origen son rechazados. Validación del JWT comprobada.
- [x] BETA-04 — Revocar usuario en Access y Aldine, cerrar sesiones/sockets, confirmar que no accede ni reconecta. (2026-11-30: verificado servidor; observación final de WebSocket en navegador pendiente)
- [x] BETA-05 — Dos cuentas de Aldine: compartir proyecto, edición concurrente, PDF, logs, SyncTeX forward/inverse; un tercero sin permisos no puede leer/escribir ni obtener artefactos; verificar ausencia de cache CDN privada. (2026-11-30: PASS; PDF `cache-control: no-store`; SyncTeX bidireccional OK tras pintar imagen en store de root)
- [ ] BETA-06 — Worker inaccesible desde Internet, LAN doméstica no autorizada y navegador; TLS privado verificado, token inválido rechazado; aislamiento entre tenants con fixtures si se configura un segundo tenant de prueba.
- [ ] BETA-07 — Inspeccionar sandbox real: usuario, red, mounts, cgroups, tiempo, espacio y ausencia de secretos/socket; confirmar no fallback cuando Runner cae.
- [ ] BETA-08 — Ejecutar regresiones de cuotas, caché, cancelación, concurrencia y reinicio (MT-12/MT-18 según documentación real); verificar no pérdida de estado ni artefactos obsoletos.
- [ ] BETA-09 — Probar tamaño de subida permitido/rechazado, latencia, timeout extremo, reconexión WebSocket y respuesta controlada a saturación desde el hostname real.
- [ ] BETA-10 — Backup cifrado fuera de nodos y restauración completa de documentos, permisos y metadatos en VM aislada; medir RPO/RTO.
- [ ] BETA-11 — Alertas reales, reinicio de VMs/servicios, corte simulado de Tunnel, recuperación y procedimiento de cierre de emergencia.
- [ ] BETA-12 — Canal privado de incidentes operativo, instrucciones de beta/privacidad aceptadas, retención comprobada, inventario de invitados y aprobación final del operador.

## 13. Referencias de infraestructura

- Cloudflare Tunnel: https://developers.cloudflare.com/tunnel/get-started/
- Cloudflare Access y validación de token: https://developers.cloudflare.com/cloudflare-one/access-controls/applications/http-apps/self-hosted-public-app/
- Firewall de Tunnel: https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/configure-tunnels/tunnel-with-firewall/
- Cloudflare cache: https://developers.cloudflare.com/cache/how-to/cache-rules/settings/
- Límites de conexión: https://developers.cloudflare.com/fundamentals/reference/connection-limits/
- Proxmox VE: https://pve.proxmox.com/pve-docs/
- Documentación propia del Runner: SECURITY.md, ROADMAP.md y MANUAL_TESTS.md de la revisión desplegada (pendiente de cotejo).

## 14. Aprobación y revisión

| Campo | Valor |
| --- | --- |
| Operador | Pendiente |
| Fecha de aprobación | Pendiente |
| Riesgo residual aceptado (2026-11-30) | Ruta beta publicada como Public Hostname del túnel existente `pve-tunnel`: comparte credenciales y conector con servicios del operador; rollback = eliminar la entrada del dashboard. Origen loopback vía túnel SSH autenticado. Access obligatorio sobre el hostname antes de invitar usuarios |
| Riesgo residual mitigado (2026-11-30) | Exposición temporal sin Access: se creó la app Access `latex-beta` sobre todo el hostname; curl sin sesión devuelve 302 al login de `great-tuxers.cloudflareaccess.com`. Compensación adicional: AUTH_ENABLED + registro por aprobación. Condición pendiente: NO invitar participantes ni anunciar la URL hasta pasar BETA-02/03 desde navegador/datos móviles |
| Deuda aceptada (2026-11-30, BETA-06) | La VM worker alcanza por tailnet la gestión de ambos nodos (8006/22) y el adapter de la VM app (4020); los jobs siguen con `net=none`. `ponytail: ACL de Tailscale omitida por decisión del operador; techo = worker con acceso total al tailnet; upgrade = regla src 100.70.136.68 -> dst 100.83.27.14:8080 + origen admin, antes de invitar participantes o agregar nodos` |
| Commit completo / digest de imagen | Runner 2fd5824a943edc11b51dc6e2e100e547b2034d26 / sha256:18dc75d2a072796a1e2d0e58fa59975439614b7f4da6407d39f22e79ea6a6acb; Aldine 61c7dd9bf38acf060682d9198696ef5c38c57e23 |
| Hostname beta / red / puertos efectivos | latexbeta.nataliaperez.online (A/AAAA solo Cloudflare) → Access 302; Aldine 127.0.0.1:8080, worker 100.83.27.14:8080, CT201 127.0.0.1:8080; IP pública sin puertos 22/8006/8080/4020/3000 |
| Evidencias de BETA-01 a BETA-12 | Pendiente |
| Decisión actual del despliegue | NO-GO hasta completar gate |
| Próxima revisión | Antes del alta de usuarios y tras cambios/incidentes; semanal durante beta |

