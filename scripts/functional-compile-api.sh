#!/usr/bin/env bash
# Regresiones funcionales del contrato de la Compile API contra un latex-api
# en ejecución (por defecto CT 103:127.0.0.1:8080). Ejecutar en el mismo host.
set -euo pipefail

API="${API:-http://127.0.0.1:8080}"
TOK_FILE="${TOK_FILE:-/etc/latex-sandbox-runner/tokens}"
PODMAN_USER="${PODMAN_USER:-}"   # en CT 103 los jobs rootless pertenecen a latex
[ -r "$TOK_FILE" ] || { echo "ERROR: no legible $TOK_FILE" >&2; exit 2; }
TOK_A="$(awk 'NR==1{print $1}' "$TOK_FILE")"
TOK_ADMIN="$(awk '$3=="admin"{print $1; exit}' "$TOK_FILE")"
LAB="$(mktemp -d "${TMPDIR:-/tmp}/lsr-api-contract.XXXXXXXX")"

submit() {
  local tok="$1" tex="$2" key="${3:-}"
  local args=(-sS -m 20 -X POST "$API/v1/jobs" -H "Authorization: Bearer $tok" -F "main.tex=@$tex")
  [ -z "$key" ] || args+=(-H "Idempotency-Key: $key")
  curl "${args[@]}"
}

state_of() {
  curl -sS -m 10 -H "Authorization: Bearer $1" "$API/v1/jobs/$2" \
    | python3 -c 'import json,sys;print(json.load(sys.stdin).get("state",""))'
}

wait_state() {
  local tok="$1" id="$2" want="$3" st=""
  for _ in $(seq 1 45); do
    st="$(state_of "$tok" "$id")"
    case "$st" in
      succeeded|failed|cancelled|timed_out) break ;;
    esac
    sleep 2
  done
  [ "$st" = "$want" ] || { echo "  FAIL $id: esperaba $want, obtuvo $st"; exit 1; }
}

printf 'API: %s  tokens=%s  evidencia=%s\n' "$API" "$TOK_FILE" "$LAB"

echo '== 1/6 health y autenticación =='
code="$(curl -sS -m 5 -o /dev/null -w '%{http_code}' "$API/healthz")"
test "$code" = 200
printf '  PASS healthz sin token: 200\n'
code="$(curl -sS -m 5 -o /dev/null -w '%{http_code}' -X POST "$API/v1/jobs")"
test "$code" = 401
code="$(curl -sS -m 5 -o /dev/null -w '%{http_code}' -X POST "$API/v1/jobs" \
  -H 'Authorization: Bearer token-inexistente-de-prueba')"
test "$code" = 401
printf '  PASS POST /v1/jobs sin token y con token inválido: 401\n'

echo '== 2/6 ciclo, artefactos y cabeceras =='
mkdir -p "$LAB/hello"
printf '\\documentclass{article}\\begin{document}API-CONTRACT-MARKER\\end{document}\n' \
  > "$LAB/hello/main.tex"
resp="$(submit "$TOK_A" "$LAB/hello/main.tex")"
echo "$resp" > "$LAB/submit.json"
code="$(curl -sS -m 20 -o /dev/null -w '%{http_code}' -X POST "$API/v1/jobs" \
  -H "Authorization: Bearer $TOK_A" -F "main.tex=@$LAB/hello/main.tex")"
test "$code" = 202
id="$(python3 -c 'import json;print(json.load(open("'$LAB'/submit.json")).get("id",""))')"
test -n "$id"
wait_state "$TOK_A" "$id" succeeded
printf '  PASS job %s -> succeeded\n' "$id"

for name in output.pdf output.log compile.log output.synctex.gz; do
  code="$(curl -sS -m 10 -H "Authorization: Bearer $TOK_A" \
    -o "$LAB/$name" -w '%{http_code}' "$API/v1/jobs/$id/artifacts/$name")"
  test "$code" = 200 || { echo "  FAIL artefacto $name http=$code"; exit 1; }
  test -s "$LAB/$name"
done
test "$(head -c 5 "$LAB/output.pdf")" = '%PDF-'
gzip -t "$LAB/output.synctex.gz"
curl -sS -m 10 -D "$LAB/pdf-headers.txt" -o /dev/null \
  -H "Authorization: Bearer $TOK_A" "$API/v1/jobs/$id/artifacts/output.pdf"
grep -qi 'content-disposition: attachment' "$LAB/pdf-headers.txt"
grep -qi 'content-type: application/octet-stream' "$LAB/pdf-headers.txt"
grep -qi 'x-content-type-options: nosniff' "$LAB/pdf-headers.txt"
printf '  PASS 4 artefactos permitidos, PDF/SyncTeX válidos y cabeceras de descarga\n'
for bad in main.tex '../main.tex' '..%2Fmain.tex'; do
  code="$(curl -sS -m 10 -H "Authorization: Bearer $TOK_A" -o /dev/null \
    -w '%{http_code}' "$API/v1/jobs/$id/artifacts/$bad")"
  case "$code" in 400|404) ;; *) echo "  FAIL artefacto $bad http=$code"; exit 1 ;; esac
done
printf '  PASS artefactos no permitidos rechazados\n'

echo '== 3/6 idempotencia =='
key="contract-idem-$$"
r1="$(submit "$TOK_A" "$LAB/hello/main.tex" "$key")"
r2="$(submit "$TOK_A" "$LAB/hello/main.tex" "$key")"
i1="$(python3 -c 'import json,sys;print(json.load(sys.stdin).get("id",""))' <<<"$r1")"
i2="$(python3 -c 'import json,sys;print(json.load(sys.stdin).get("id",""))' <<<"$r2")"
test -n "$i1" && test "$i1" = "$i2"
printf '  PASS Idempotency-Key devuelve el mismo job: %s\n' "$i1"

echo '== 4/6 error de compilación =='
mkdir -p "$LAB/bad"
printf '\\documentclass{article}\\begin{document}\\ComandoInexistente\\end{document}\n' \
  > "$LAB/bad/main.tex"
r="$(submit "$TOK_A" "$LAB/bad/main.tex")"
bid="$(python3 -c 'import json,sys;print(json.load(sys.stdin).get("id",""))' <<<"$r")"
wait_state "$TOK_A" "$bid" failed
code="$(curl -sS -m 10 -H "Authorization: Bearer $TOK_A" -o /dev/null \
  -w '%{http_code}' "$API/v1/jobs/$bid/artifacts/output.pdf")"
test "$code" = 404
curl -sS -m 10 -H "Authorization: Bearer $TOK_A" \
  -o "$LAB/bad-output.log" "$API/v1/jobs/$bid/artifacts/output.log"
grep -q 'Undefined control sequence' "$LAB/bad-output.log"
printf '  PASS job %s -> failed con log TeX y sin PDF\n' "$bid"

echo '== 5/6 cancelación real =='
mkdir -p "$LAB/slow"
printf '\\documentclass{article}\\begin{document}\\loop\\iftrue\\repeat\\end{document}\n' \
  > "$LAB/slow/main.tex"
r="$(submit "$TOK_A" "$LAB/slow/main.tex")"
sid="$(python3 -c 'import json,sys;print(json.load(sys.stdin).get("id",""))' <<<"$r")"
running=0
for _ in $(seq 1 20); do
  st="$(state_of "$TOK_A" "$sid")"
  if [ "$st" = running ]; then running=1; break; fi
  if [ "$st" = failed ] || [ "$st" = succeeded ]; then break; fi
  sleep 1
done
test "$running" -eq 1 || { echo "  FAIL no se observó estado running ($st)"; exit 1; }
curl -sS -m 10 -X DELETE -H "Authorization: Bearer $TOK_A" \
  -o /dev/null "$API/v1/jobs/$sid"
wait_state "$TOK_A" "$sid" cancelled
printf '  PASS job %s -> cancelled\n' "$sid"

echo '== 6/6 métricas y limpieza =='
if [ -n "$TOK_ADMIN" ]; then
  code="$(curl -sS -m 5 -H "Authorization: Bearer $TOK_A" -o /dev/null \
    -w '%{http_code}' "$API/metrics")"
  test "$code" != 200
  curl -sS -m 5 -H "Authorization: Bearer $TOK_ADMIN" \
    -o "$LAB/metrics.txt" "$API/metrics"
  grep -q 'jobs_total' "$LAB/metrics.txt"
  grep -q 'queue_depth' "$LAB/metrics.txt"
  printf '  PASS /metrics: token no-admin rechazado, admin expone contadores\n'
fi
if [ -n "$PODMAN_USER" ]; then
  containers="$(su - "$PODMAN_USER" -c "podman ps -a --filter name=latex-job- --format '{{.ID}}'")"
else
  containers="$(podman ps -a --filter name=latex-job- --format '{{.ID}}')"
fi
test -z "$containers" || { echo "  FAIL contenedores residuales: $containers"; exit 1; }
printf '  PASS sin contenedores residuales\n'
printf '\nTODAS LAS REGRESIONES DEL CONTRATO DE LA COMPILE API PASARON\n'
