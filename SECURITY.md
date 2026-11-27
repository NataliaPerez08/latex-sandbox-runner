# Seguridad y decisión v1.0

Alcance: LaTeX Sandbox Runner como worker de compilación para beta privada multi-tenant (Aldine, Overleaf CE). Este documento resume el modelo de amenazas, el riesgo residual medido y la decisión go/no-go del criterio de salida v1.0.

## Modelo de amenazas

Activos: documentos fuente de usuarios (confidencialidad), resultados de compilación (integridad), disponibilidad del worker.

Actores: autor de documentos hostiles (el caso principal), tenant ruidoso o malicioso (abuso de recursos), atacante de red (la API escucha en 127.0.0.1 o red privada con bearer token).

Superficies y mitigaciones (verificadas en MANUAL_TESTS):

| Superficie | Mitigación | Evidencia |
|---|---|---|
| Upload multipart | Allowlist de nombres, sin paths absolutos ni `..`, sin symlinks, tope 32 MB/archivo | MT-18c/d, tests de `fs.go` |
| Ejecución | Contenedor efímero rootless, red deshabilitada, recursos acotados, timeout con terminación real | MT-08, MT-15j/k |
| Resultados | Tar con allowlist estricta (`output.*` + aux fijos); nunca extraído en el host — bytes opacos | `runner.Allowed`, MT-18 |
| Aux incrementales | No confiables por diseño: solo latexmk los lee dentro del sandbox; checksums autocorrigen estado inyectado; copyback solo en éxito | MT-17d, MT-18a/b |
| API | Token → tenant, 404 a jobs ajenos, rate/quota/queue; rechazos tempranos drenan el body (429/503 limpios) | MT-12, MT-18e/f |
| Adaptadores | Snapshot efímero del compile dir; `DATA_DIR` nunca montado en jobs; resultados publicados con 0644 solo al terminar | MT-14, MT-15, MT-16 |

## Riesgos residuales

- **Runtime runc rootless** (no gVisor/microVM): un escape de contenedor implica acceso al usuario del worker. Mitigado: rootless, worker dedicado, sin datos persistentes en el worker.
- **Superficie de pdflatex/latexmk** grande por naturaleza; mitigada por el sandbox y la allowlist de artefactos.
- **Sin auditoría independiente**: las pruebas son del propio proyecto (lab). No sustituyen una revisión externa.
- **Ops de producción no implementadas**: respaldos, alertas y runbooks quedan fuera del lab.
- **gVisor rootless bloqueado en podman 3.4** (ver MT-18g); la alternativa es workers dedicados root-en-VM o podman ≥4.x.

## Políticas

- **Actualizaciones**: imagen fijada por digest; tras reconstruir base o paquetes, re-validar MT-15 y MT-17 antes de desplegar.
- **Retención**: `-retention` (24 h por defecto) borra jobs terminados; los compile dirs siguen el ciclo de vida del CLSI (CACHE_LIMIT/90 min).
- **Incidentes**: rotación de tokens = regenerar el token-file y reiniciar; compromiso de worker = recrear la VM (sin estado persistente que preservar).

## Decisión go/no-go (v1.0)

**GO condicionado** para beta privada multi-tenant con runc rootless: aislamiento verificado end-to-end (MT-15/16/17), adversariales sobre la superficie aux PASS (MT-18a–d), carga con cuota y cola correctas (MT-18e/f).

**NO-GO** para SaaS público hasta: (1) auditoría independiente, (2) runtime reforzado en workers dedicados — gVisor validado a +38% en doc grande, viable; rootless requiere podman ≥4.x —, (3) respaldos, alertas y runbooks, (4) política de abuso formal. El número de versión no autoriza SaaS público.
