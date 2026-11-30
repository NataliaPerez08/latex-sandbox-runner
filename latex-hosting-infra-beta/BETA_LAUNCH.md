# Private Beta Launch — acta de aprobación

Estado inicial: NO-GO; sin despliegue verificado.

## Identificación
- Operador responsable / suplente: pendiente
- Ventana y fecha UTC: pendiente
- Hostname / tunnel UUID / VMIDs: pendiente
- SHA completo Runner / Aldine / adaptador / digests: pendiente
- Canal privado de soporte y seguridad: pendiente
- Riesgo residual aceptado (referencia a SECURITY del Runner): pendiente

## Checklist
- [ ] BETA-01..12 con evidencia y BETA-13 sin regresiones.
- [ ] Inventario validado, backups y restore real, métricas y alertas.
- [x] Access restrictivo antes de invitaciones; token independiente y sin fallback local. (2026-11-30: app `latex-beta` zone-scoped + política Allow solo `nataliaapr08@gmail.com`; sin Everyone/Bypass; verificación HTTP 302 al login; pendiente prueba navegador en BETA-02/03)
- [ ] Condiciones del Runner para beta privada satisfechas; revisar runtime residual, no abrir SaaS público.
- [ ] Aviso de privacidad aplicable y condiciones comunicadas: alojamiento propio, Cloudflare, acceso del operador, sin SLA, retención/exportación/borrado, sin documentos sensibles.
- [ ] Aprobación explícita del operador y revisión de capacidad para cinco participantes.

## Lanzamiento y seguimiento
1. Autorizar primero dos cuentas de prueba, después hasta cinco invitados.
2. Validar inicio de sesión, creación de proyecto, colaboración, compilación y exportación.
3. Medir uso de recursos y errores durante piloto (propuesta: 30 días); revisión semanal.
4. No ampliar acceso hasta evaluar incidentes, carga, costos y feedback.
5. Si hay fuga, bypass, escape, pérdida de integridad o backup no recuperable: suspender conforme a SECURITY.md.

Decisión final: [ ] GO privado condicionado / [ ] NO-GO. Fecha y firma/aceptación del operador: pendiente. No es certificación de seguridad.
