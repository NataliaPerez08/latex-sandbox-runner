# Adaptador Overleaf CE (v0.6)

`cmd/overleaf-adapter` reemplaza el sandbox de Server Pro del CLSI de [Overleaf CE](https://github.com/overleaf/overleaf) (monorepo fijado en `e039ad2`) exponiendo el contrato exacto que espera `DockerRunner.js` del CLSI — código abierto, sin componentes de Server Pro.

## Contrato CLSI

| Método | Ruta | Descripción |
| --- | --- | --- |
| `POST` | `/run` | Crea el job y responde `{status:"run", token}`. |
| `POST` | `/result` | Espera el resultado y lo escribe en el output dir. |
| `DELETE` | `/:token` | Cancelación (`/stop` del CLSI → `terminated`). |
| `GET` | `/healthz` | Health check. |

El CLSI externo corre en Podman con `DOCKER_RUNNER=true` y `SANDBOX_ADAPTER_URL` apuntando al adaptador; el `DockerRunner.js` original se monta read-only.

## Flujo

1. El CLSI prepara el compile dir como siempre.
2. El adaptador lo snapshottea (archivos regulares, 512 entradas / 32 MiB), deriva el root del comando latexmk y lo sube multipart a la Compile API.
3. Copia de vuelta `output.log`, `output.pdf`, `stdout.log` y `synctex.gz` con modo `0644` para que el nginx del CLSI los sirva.
4. `options.timeout` del CLSI (segundos) se traduce al plazo del job.

SyncTeX forward/inverse se resuelve con el CLI `synctex` en contenedor efímero `--network=none` con la imagen del sandbox; los paths del contenedor se mapean a paths de proyecto. El wordcount lo sirve el CLSI nativo.

## Compilación incremental (v0.7)

El adaptador copia de vuelta el estado auxiliar de latexmk al compile dir, que lo conserva entre compiles como el CLSI nativo. Como el CLSI borra los outputs del build anterior antes de cada compile, el adaptador cachea en memoria el último PDF por compile dir (tope 100 dirs) y lo inyecta en el snapshot. Sin esa inyección, cada recompile tibia pagaría un pase extra por `no_dest`.

Medición E2E (MT-17): frío **2729 ms / 3 pases** → tibio sin cambios **622 ms / 0 pases** → con edición **1229 ms / 1 pase**, PDF correcto.

## Validación E2E

- **MT-15** (regresión del contrato CLSI, 11 casos): básico, errores, subdirectorio, synctex, wordcount, doc de 20000 párrafos, stop, timeout y aislamiento concurrente.
- **MT-16** (stack completo): mongo 8.0 en replica set + redis + imagen sharelatex oficial en Podman rootless, dos usuarios con sesiones reales (alice admin, bob colaborador), proyecto compartido, PDF servido por nginx del CLSI, SyncTeX bidireccional y wordcount vía web.
- Cada job del CLSI es un contenedor efímero con solo su upload; compiles de proyectos distintos corren aislados.
