#!/bin/sh
set -eu
auth="Authorization: Bearer $(cat /run/secrets/runner_token)"
fetch() { wget -T 30 -q -O - --header="$auth" "$@"; }
run_plan() {
  i=0
  while fetch "$SERVER/ci/step?id=$id&index=$i" >/tmp/step; do
    image=$(head -n1 /tmp/step)
    case "$image" in
      END) test "$i" -gt 0; return $? ;;
      ''|-*|*[!a-zA-Z0-9./:_@-]*) echo 'Imagen inválida'; return 1 ;;
    esac
    echo ">>> $(sed -n '2p' /tmp/step) [$image]"
    script=$(tail -n+3 /tmp/step)
    name="sdv-$HOSTNAME-$id-$i"
    if ! timeout 300 docker run --name "$name" --rm -i --network none --read-only \
      --cap-drop ALL --security-opt no-new-privileges --pids-limit "$CI_JOB_PIDS" \
      --cpus "$CI_JOB_CPUS" --memory "$CI_JOB_MEMORY" --memory-swap "$CI_JOB_MEMORY" -u 65534:65534 \
      --tmpfs /tmp:rw,size=64m,mode=1777 --log-driver none --entrypoint /bin/sh "$image" \
      -ec 'mkdir /tmp/project && cd /tmp/project && tar xf - && exec /bin/sh -c "$1"' sdv "$script" </tmp/src.tar; then
      docker container kill "$name" >/dev/null 2>&1 || true
      return 1
    fi
    i=$((i+1))
  done
  echo "No se pudo descargar el trabajo"
  return 1
}
while :; do
  id=$(fetch --post-data='' "$SERVER/ci/next") || id=
  case "$id" in ''|*[!0-9]*) sleep 5; continue;; esac
  ok=0
  echo "Pipeline #$id"
  if fetch "$SERVER/ci/archive?id=$id" >/tmp/src.tar; then
    if run_plan >/tmp/result 2>&1; then ok=1; fi
  else
    echo 'Error al descargar el código' >/tmp/result
  fi
  head -c 65000 /tmp/result >/tmp/log
  fetch --post-file=/tmp/log "$SERVER/ci/result?id=$id&ok=$ok" || echo "No se pudo entregar el resultado"
  rm /tmp/src.tar /tmp/result /tmp/log
done
