#!/usr/bin/env bash
# Functional LaTeX tests against a real rootless Podman sandbox.
# Run from WSL/Linux (not from the Windows host). Requires podman, go,
# poppler-utils (pdfinfo/pdftotext) and network access for the image build.
set -euo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO"

IMAGE="${IMAGE:-localhost/latex-sandbox-runner:dev}"
TAG_FULL="${TAG_FULL:-localhost/latex-sandbox-runner:full}"
LAB="${LAB:-$(mktemp -d "${TMPDIR:-/tmp}/lsr-functional.XXXXXXXX")}"
BIN="${BIN:-$LAB/latex-sandbox-runner}"

printf 'Repositorio: %s\nImagen: %s (y %s)\nLaboratorio: %s\n' \
    "$REPO" "$IMAGE" "$TAG_FULL" "$LAB"
mkdir -p "$LAB/evidence"

echo '== 1/6 construir imagen full y binario =='
podman build -t "$IMAGE" -t "$TAG_FULL" -f Containerfile .
podman image inspect "$IMAGE" --format 'Imagen: {{.Id}}  tamaño: {{.Size}} bytes'
go vet ./...
go test ./...
go build -buildvcs=false -o "$BIN" .

echo '== 2/6 verificar que la imagen es full =='
# kpsewhich solo existe en TeX Live; estas librerías no estaban en la imagen
# reducida anterior (TikZ/pgfplots, fuentes extra, clases beamer, Biber).
for spec in 'pgfplots.sty|pgfplots' 'newtxtext.sty|newtxtext' \
            'beamer.cls|beamer' 'biblatex.sty|biblatex' 'siunitx.sty|siunitx' \
            'algorithm.sty|algorithm' 'algpseudocode.sty|algorithmicx'; do
    file="${spec%%|*}"; human="${spec##*|}"
    path="$(podman run --rm --pull=never --network=none \
        --entrypoint kpsewhich "$IMAGE" "$file")"
    test -n "$path"
    printf '  %-12s -> %s\n' "$human" "$path"
done
podman run --rm --pull=never --network=none \
    --entrypoint biber "$IMAGE" --version | head -2

echo '== 3/6 compilaciones funcionales =='
run_case() {
    name="$1" project="$2" marker="$3" min_pages="$4"
    out="$LAB/$name"
    "$BIN" -input "$project" -output "$out" -image "$IMAGE"
    test -s "$out/output.pdf"
    test -s "$out/output.log"
    test -s "$out/compile.log"
    gzip -t "$out/output.synctex.gz"
    pdfinfo "$out/output.pdf" > "$LAB/evidence/$name-pdfinfo.txt"
    pages="$(awk '/^Pages:/{print $2}' "$LAB/evidence/$name-pdfinfo.txt")"
    test "${pages:-0}" -ge "$min_pages"
    pdftotext "$out/output.pdf" - > "$LAB/evidence/$name.txt"
    grep -Fq "$marker" "$LAB/evidence/$name.txt"
    printf '  PASS %-10s paginas=%s marker=%s\n' "$name" "$pages" "$marker"
}

run_case hello       examples/hello      'Hello from LaTeX Sandbox Runner.'  1
run_case multilib    examples/multilib   'MULTILIB-SANDBOX-MARKER'           1
run_case beamer      examples/beamer     'BEAMER-SANDBOX-MARKER'             1
run_case fonts       examples/fonts      'FONTS-EXTRA-SANDBOX-MARKER'        1
run_case algorithms  examples/algorithms 'ALGORITHM-SANDBOX-MARKER'          1
run_case spanish     examples/spanish    'SPANISH-SANDBOX-MARKER'            1
# El proyecto multilibrería además debe resolver la citación con Biber.
grep -Fq 'Compilación aislada con TeX Live completo' "$LAB/evidence/multilib.txt"
# Spanish debe conservar UTF-8 en el texto extraído.
grep -Fq 'ñ á é í ó ú ü ¿? ¡!' "$LAB/evidence/spanish.txt"

echo '== 4/6 documento largo, concurrencia y allowlist de artefactos =='
# Documento con TOC y 60 referencias cruzadas: latexmk debe hacer varios pasos.
mkdir -p "$LAB/longdoc-project"
{
    cat <<'TEX'
\documentclass{article}
\usepackage[utf8]{inputenc}
\usepackage{hyperref}
\begin{document}
LONGDOC-SANDBOX-MARKER
\tableofcontents
TEX
    for i in $(seq 1 60); do
        printf '\\section{Seccion %d}\\label{sec:%d}\n' "$i" "$i"
        printf 'Contenido %d con ref \\ref{sec:1} y pagina \\pageref{sec:1}.\n' "$i"
    done
    echo '\end{document}'
} > "$LAB/longdoc-project/main.tex"
run_case longdoc "$LAB/longdoc-project" 'LONGDOC-SANDBOX-MARKER' 3
grep -Fq 'Seccion 60' "$LAB/evidence/longdoc.txt"

# Dos trabajos simultáneos con marcadores distintos: sin contaminación cruzada.
for tenant in A B; do
    mkdir -p "$LAB/concurrent-$tenant"
    cat > "$LAB/concurrent-$tenant/main.tex" <<TEX
\\documentclass{article}
\\begin{document}
CONCURRENT-$tenant-SYNTHETIC
\\end{document}
TEX
done
"$BIN" -input "$LAB/concurrent-A" -output "$LAB/concurrent-A-out" -image "$IMAGE" \
    > "$LAB/evidence/concurrent-A.log" 2>&1 &
a=$!
"$BIN" -input "$LAB/concurrent-B" -output "$LAB/concurrent-B-out" -image "$IMAGE" \
    > "$LAB/evidence/concurrent-B.log" 2>&1 &
b=$!
wait "$a"; ra=$?
wait "$b"; rb=$?
test "$ra" -eq 0 && test "$rb" -eq 0
pdftotext "$LAB/concurrent-A-out/output.pdf" "$LAB/evidence/concurrent-A.txt"
pdftotext "$LAB/concurrent-B-out/output.pdf" "$LAB/evidence/concurrent-B.txt"
grep -Fq 'CONCURRENT-A-SYNTHETIC' "$LAB/evidence/concurrent-A.txt"
grep -Fq 'CONCURRENT-B-SYNTHETIC' "$LAB/evidence/concurrent-B.txt"
! grep -Fq 'CONCURRENT-B-SYNTHETIC' "$LAB/evidence/concurrent-A.txt"
! grep -Fq 'CONCURRENT-A-SYNTHETIC' "$LAB/evidence/concurrent-B.txt"
printf '  PASS concurrencia: A=%s B=%s, marcadores aislados\n' "$ra" "$rb"

# Solo los nombres permitidos pueden salir del contenedor.
allowed=' compile.log output.pdf output.log output.synctex.gz output.aux output.fls output.fdb_latexmk output.toc output.lof output.lot output.out output.bbl output.blg output.bcf output.run.xml '
for f in "$LAB/hello"/*; do
    b="$(basename "$f")"
    case "$allowed" in
        *" $b "*) ;;
        *) echo "  FAIL artefacto inesperado: $b"; exit 1 ;;
    esac
done
test "$(stat -c %a "$LAB/hello")" = 700
test "$(stat -c %a "$LAB/hello/output.pdf")" = 600
printf '  PASS allowlist de artefactos y permisos 0700/0600\n'

echo '== 5/6 entradas inválidas y error TeX =='
expect_fail() {
    name="$1" dir="$2"
    set +e
    "$BIN" -input "$dir" -output "$LAB/$name-out" -image "$IMAGE" \
        > "$LAB/evidence/$name.log" 2>&1
    rc=$?
    set -e
    test "$rc" -ne 0 || { echo "  FAIL $name: esperaba error"; exit 1; }
    printf '  PASS %-12s exit=%s\n' "$name" "$rc"
}
mkdir -p "$LAB/no-main" "$LAB/link" "$LAB/many"
cp examples/hello/main.tex "$LAB/link/"
ln -s main.tex "$LAB/link/alias.tex"
cp examples/hello/main.tex "$LAB/many/"
for i in $(seq 1 513); do : > "$LAB/many/f-$i"; done
expect_fail no-main "$LAB/no-main"
expect_fail link    "$LAB/link"
expect_fail many    "$LAB/many"
set +e
"$BIN" -input examples/hello -output "$LAB/hello" -image "$IMAGE" \
    > "$LAB/evidence/exists.log" 2>&1
rc=$?
set -e
test "$rc" -ne 0
printf '  PASS %-12s exit=%s\n' exists "$rc"

mkdir -p "$LAB/bad"
cat > "$LAB/bad/main.tex" <<'TEX'
\documentclass{article}
\begin{document}
\ComandoInexistenteDePrueba
\end{document}
TEX
expect_fail tex-error "$LAB/bad"
test -s "$LAB/tex-error-out/compile.log"
grep -Fq 'Undefined control sequence' "$LAB/tex-error-out/output.log"

echo '== 6/6 limpieza =='
containers="$(podman ps -a --filter name=latex-job- --format '{{.ID}}')"
test -z "$containers" || { echo "Contenedores residuales: $containers"; exit 1; }
printf '  PASS sin contenedores residuales\n'

printf '\nTODAS LAS PRUEBAS FUNCIONALES PASARON. Evidencia: %s\n' "$LAB"
