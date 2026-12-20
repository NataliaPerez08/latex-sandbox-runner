# Inicio rápido

Todo se ejecuta en **WSL2 Debian** (Go, Podman rootless y pruebas). El host Windows solo aloja el repositorio y la edición; no validar contenedores en él.

## Requisitos

```bash
sudo apt-get update
sudo apt-get install -y go podman
podman info --format '{{.Host.Security.Rootless}} {{.Host.CgroupsVersion}}'
# Debe imprimir: true v2
```

Ejecutar sin `sudo`. Si Podman falla, revisar `/etc/subuid`, `/etc/subgid`, la sesión systemd de usuario y la delegación de cgroups v2. **No desactivar los controles** para hacer pasar una prueba.

## Compilar y ejecutar

```bash
go test ./...
go vet ./...
go build -o latex-sandbox-runner .

podman build -t localhost/latex-sandbox-runner:dev -f Containerfile .

./latex-sandbox-runner \
  -input examples/hello \
  -output ./result-hello

ls -l result-hello
```

El directorio de resultados **debe ser nuevo** y estar fuera del proyecto de entrada. La imagen de desarrollo usa paquetes de Debian bookworm y no está fijada por digest; construirla requiere Internet, compilar no. Para image builds sin privilegios existe `Containerfile.dev`.

## Resultado esperado

El directorio de salida contiene únicamente nombres permitidos de archivos regulares (`output.pdf`, `output.log`, `output.synctex.gz`, `output.aux`), escritos con permisos privados. Cualquier ruta con `..`, enlace simbólico o nombre no incluido en la allowlist se rechaza.

## Servicio local

Para exponer la [Compile API](../api/compile-api.md) en lugar de la CLI:

```bash
printf 'mi-token alpha\nadmin-token ops admin\n' > tokens
chmod 600 tokens

go run ./cmd/latex-api \
  -addr 127.0.0.1:8080 \
  -token-file tokens \
  -jobs ./jobs
```

El archivo de tokens debe ser `0600`: una sola línea de campo mapea al tenant `default`, dos campos son `<token> <tenant>` y un tercer campo `admin` habilita `/metrics` (ver [Compile API](../api/compile-api.md#health-y-metricas)).

## Compilación de la documentación

```bash
python3 -m pip install -r requirements-docs.txt   # o pip en Windows
mkdocs serve                                      # servidor local con recarga
mkdocs build --strict                             # validación y sitio estático en site/
```

La referencia Go se genera desde el código con `scripts/gen-api-ref.sh` (dentro de WSL).
