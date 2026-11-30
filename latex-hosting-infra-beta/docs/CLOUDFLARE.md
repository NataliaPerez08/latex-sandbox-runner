# Cloudflare — agregar un túnel sin interrumpir los actuales

Precondiciones: cuenta y zona ya existentes, VM app funcional y origen confinado, hostname libre aprobado, permiso de administración del operador. No migrar DNS ni instalar nuevamente Cloudflare en la infraestructura existente.

## 1. Inventario y protección
1. Registrar nombres/estado/hostnames de túneles actuales desde el panel, sin tokens; comprobar una URL de salud autorizada por servicio como referencia.
2. Confirmar hostname elegido (ejemplo `beta.example.com`) y ausencia de conflicto DNS/Access/rutas. Si hay conflicto, elegir otro hostname; no sobrescribir.
3. Crear aplicación Access self-hosted que cubra todo el hostname; política Allow solo para invitados autorizados, sin Bypass ni Everyone. MFA administrativo, preferir IdP con MFA. Inicialmente permitir únicamente cuentas de prueba del operador.
4. Registrar audiencia (AUD) y team de Access localmente. Configurar bypass CDN de cache limitado al hostname beta, sin alterar reglas globales; comprobar `Cache-Control` apropiado en datos privados.

## 2. Nuevo túnel
1. En Zero Trust / Networking > Tunnels (el nombre de menú puede variar), crear túnel administrado remotamente `latex-beta`. Guardar UUID y alias, nunca token en Git/chat.
2. **Decisión del operador (2026-11-30):** no se crea túnel dedicado. La beta se publica como Public Hostname del túnel existente `pve-tunnel` (gestionado por dashboard; `config.yml` del conector queda intacto). El origen se alcanza por túnel SSH autenticado (`latex-beta-ssh-tunnel.service`: usuario `cforigin` sin shell en la VM, clave con `from=` y `permitopen=127.0.0.1:8080`, ruta estática y excepciones de firewall estrechas en el nodo). Verificar salida TCP/UDP 7844 conforme a documentación. Registrar versión, ubicación y UUID. No exponer ninguna interfaz administrativa.

## 3. Ruta y origen
En el túnel existente, dashboard > Public Hostname: hostname `latexbeta.nataliaperez.online`, origen `http://127.0.0.1:8080` (loopback del CT 201, redirigido por túnel SSH autenticado al loopback real de Aldine en la VM app; Aldine permanece loopback-only). No deshabilitar verificación TLS para corregir un certificado.

Activar Protect with Access con team/AUD correctos. Alternativa solo si se documenta y prueba validación JWT en el origen. No confiar en encabezados sin verificar. El dashboard puede crear registro DNS de ruta automáticamente. Confirmar que no se agregó ninguna ruta de red privada genérica, wildcard, Runner, SSH o Proxmox.

## 4. Prueba y reversión
Desde datos móviles y sesiones separadas probar: usuario no autorizado bloqueado, usuario de prueba autorizado, autenticación Aldine, PDF/SyncTeX/WebSocket, uploads, timeout y cabeceras de cache. Revocar acceso en ambos sistemas y verificar reconexión. Repetir comprobación de URLs preexistentes, registrar que siguen funcionando.

Ante problema, bloquear Access beta y deshabilitar/eliminar únicamente la ruta del hostname beta; verificar DNS y retirar solo el registro creado para ella si corresponde. Detener solo el nuevo conector. Revocar credencial del túnel nuevo si está comprometida; no rotar ni borrar túneles de terceros. Mantener los datos y evidencia; seguir runbook de operaciones. No eliminar una aplicación Access mientras la ruta esté pública.

## Referencias
- https://developers.cloudflare.com/tunnel/get-started/
- https://developers.cloudflare.com/tunnel/concepts/routing/
- https://developers.cloudflare.com/reference-architecture/design-guides/identity-gated-edge/
- https://developers.cloudflare.com/tunnel/configuration/
- https://developers.cloudflare.com/fundamentals/reference/connection-limits/
