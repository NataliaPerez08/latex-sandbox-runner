#!/bin/sh
set -eu
umask 077
mkdir -p /work/project /work/out /work/home /work/texconf
export PATH=/usr/local/bin:/usr/bin:/bin
# R4: paranoid TeX policy without losing TeX Live's tree definitions.
# kpathsea honors the first assignment, so overrides precede the base config.
{
    printf 'shell_escape = f\nopenout_any = p\nopenin_any = p\nVARTEXFONTS = /tmp/texfonts\n'
    cat /usr/share/texlive/texmf-dist/web2c/texmf.cnf
} > /work/texconf/texmf.cnf
export TEXMFCNF=/work/texconf
export HOME=/work/home TEXMFVAR=/work/home/texmf-var TEXMFCONFIG=/work/home/texmf-config
cp -R /input/. /work/project/
# Reusable latexmk state from a previous compile of this document arrives
# as a project file; move it into the outdir so latexmk can skip work.
# fdb_latexmk checksums invalidate it when sources changed. The moved files
# are touched: cp gives sources fresh mtimes, and a target older than its
# sources forces a rerun even when checksums prove it current.
# Only a fixed allowlist of auxiliaries is reused. In particular .bcf and
# .run.xml are NOT taken from the client: they steer biber/biblatex and are
# regenerated from the sources (SBXR-04/R4).
for f in /work/project/output.*; do
    [ -e "$f" ] || continue
    case "$(basename "$f")" in
        output.aux|output.fls|output.fdb_latexmk|output.toc|output.lof|output.lot|output.out|output.bbl)
            if [ -f "$f" ] && [ ! -L "$f" ]; then
                mv "$f" /work/out/ && touch "/work/out/$(basename "$f")"
            else
                rm -f -- "$f"
            fi ;;
        # Remove every other client-supplied output.* (including .bcf,
        # .run.xml and symlinks): latexmk/biber would otherwise read them from
        # the working directory even though they were not moved to /work/out.
        *) rm -f -- "$f" ;;
    esac
done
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
for f in output.pdf output.log output.synctex.gz \
    output.aux output.fls output.fdb_latexmk output.toc output.lof \
    output.lot output.out output.bbl output.blg output.bcf output.run.xml; do
    if [ -f "$f" ] && [ ! -L "$f" ]; then set -- "$@" "$f"; fi
done
# RESULT_TAR (set by the runner) receives the archive; podman 3.4's attach
# relay can drop buffered stdout when the container exits, so large outputs
# must not travel over stdout.
tar -cf "${RESULT_TAR:--}" --no-recursion -- "$@"
exit "$status"
