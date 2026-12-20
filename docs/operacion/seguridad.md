# Seguridad

Fuente canónica: `SECURITY.md`. Alcance: el runner como worker de compilación multi-tenant de beta privada.

## Modelo de amenazas

**Activos**: documentos fuente (confidencialidad), resultados (integridad), disponibilidad del worker.

**Actores**: autor de documentos hostiles (caso principal), tenant ruidoso o malicioso, atacante de red (la API escucha en `127.0.0.1` o red privada con bearer token).

| Superficie | Mitigación |
| --- | --- |
| Upload multipart | Allowlist de nombres, sin paths absolutos ni `..`, sin symlinks, tope 32 MB/archivo |
| Ejecución | Contenedor efímero rootless, red deshabilitada, recursos acotados, timeout con terminación real |
| Resultados | TAR con allowlist estricta (`output.*` + aux fijos); nunca extraído en el host — bytes opacos |
| Aux incrementales | No confiables por diseño: solo latexmk los lee dentro del sandbox; checksums autocorrigen estado inyectado; copyback solo en éxito |
| API | Token → tenant, 404 a jobs ajenos, rate/quota/queue; rechazos tempranos drenan el body |
| Adaptadores | Snapshot efímero del compile dir; `DATA_DIR` nunca montado en jobs; resultados publicados con `0644` solo al terminar |

## Riesgos residuales

- **Runtime runc rootless** (no gVisor/microVM): un escape implica acceso al usuario del worker. Mitigado por rootless, worker dedicado y ausencia de datos persistentes.
- Superficie de pdflatex/latexmk amplia por naturaleza; mitigada por el sandbox y la allowlist de artefactos.
- **Sin auditoría independiente**: las pruebas son del propio proyecto.
- Ops de producción (respaldos, alertas, runbooks) fuera del lab.
- gVisor rootless sin límites cgroup aplicables → la vía endurecida es gVisor root-en-VM.

## Controles implementados

- Comparación constant-time contra todos los tokens, sin salida temprana que filtre cuál coincidió.
- El token-file debe ser `0600`: se rechaza al cargar si es legible por grupo u otros.
- Rotación = regenerar archivo + reiniciar; `Recover()` recompone estados.
- Cuotas: contador en memoria por proceso; tras reinicio los jobs no terminales pasan a `failed` y no filtran slots.
- Jobs en `JobsDir/<tenant>/<id>/`; operaciones sobre jobs ajenos devuelven 404.
- Adaptadores: snapshot por copia a un directorio temporal; nunca se monta el compile dir en un job.
- Caché de PDF del adaptador Overleaf keyeado por compile dir, invalidado por checksums de `fdb_latexmk`, copyback solo en éxito. No existe ruta de reutilización entre tenants.

## Políticas

- **Actualizaciones**: imagen fijada por digest; re-validar MT-15 y MT-17 tras reconstruir base o paquetes.
- **Retención**: `-retention` (24 h por defecto); los compile dirs siguen el ciclo de vida del CLSI.
- **Incidentes**: rotar tokens y reiniciar; compromiso del worker → recrear la VM.

## Decisión go/no-go (v1.0)

!!! success "GO condicionado"
    Beta privada multi-tenant con runc rootless: aislamiento verificado E2E (MT-15/16/17), adversariales sobre la superficie aux PASS (MT-18a–d), carga con cuota y cola correctas (MT-18e/f).

!!! danger "NO-GO para SaaS público"
    Hasta: (1) auditoría independiente, (2) runtime reforzado en workers dedicados, (3) respaldos, alertas y runbooks, (4) política de abuso formal. El número de versión no autoriza SaaS público.
