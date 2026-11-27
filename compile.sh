#!/bin/sh
set -eu
umask 077
mkdir -p /work/project /work/out /work/home
export HOME=/work/home TEXMFVAR=/work/home/texmf-var TEXMFCONFIG=/work/home/texmf-config
cp -R /input/. /work/project/
cd /work/project
status=0
# ROOT_FILE: project-relative root (default main.tex); -cd makes latexmk
# chdir to its directory first so relative \input paths resolve like a
# local/Aldine build.
ROOT_FILE="${ROOT_FILE:-main.tex}"
latexmk -norc -pdf -pdflatex='pdflatex -no-shell-escape %O %S' \
    -interaction=nonstopmode -f -file-line-error -synctex=1 -cd \
    -jobname=output -outdir=/work/out "./$ROOT_FILE" \
    > /work/out/compile.log 2>&1 || status=$?
cd /work/out
# Only known regular files are exported; host independently validates tar.
set -- compile.log
for f in output.pdf output.log output.synctex.gz; do
    if [ -f "$f" ] && [ ! -L "$f" ]; then set -- "$@" "$f"; fi
done
# RESULT_TAR (set by the runner) receives the archive; podman 3.4's attach
# relay can drop buffered stdout when the container exits, so large outputs
# must not travel over stdout.
tar -cf "${RESULT_TAR:--}" --no-recursion -- "$@"
exit "$status"
