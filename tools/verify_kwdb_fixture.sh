#!/usr/bin/env bash
# Run the loopback workbench fixture and verified TLS fixture on separate fresh nodes.
set -euo pipefail
umask 077

cd "$(dirname "$0")/.."
image=kwdb/kwdb@sha256:125409331004a727a585f82a02315a39e54e52446fa6b00da04f1d9483cf90d0
kwbase=/kaiwudb/bin/kwbase
out="$PWD/build/kwdb"
mkdir -p "$out" "$PWD/temp/kwdb"
export GOWORK=off CGO_ENABLED=0
race=()
if [[ ${NYADB_KWDB_RACE:-0} == 1 ]]; then
    export CGO_ENABLED=1
    race=(-race)
fi

verify() (
    mode=$1
    work=$(mktemp -d "$PWD/temp/kwdb/fixture-XXXXXXXX")
    container=
    cleanup() {
        if [[ -n $container ]]; then
            docker stop --time 3 "$container" >/dev/null || true
        fi
        for file in "$work"/*; do
            if [[ -f $file ]]; then unlink "$file"; fi
        done
        rmdir "$work"
    }
    trap cleanup EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM

    read -r port http < <(python3 - <<'PY'
import socket
with socket.socket() as sql, socket.socket() as http:
    sql.bind(("127.0.0.1", 0))
    http.bind(("127.0.0.1", 0))
    print(sql.getsockname()[1], http.getsockname()[1])
PY
    )
    # The daemon may have no bridge NAT support. Bind both services explicitly
    # to the loopback interface and clean up only the returned container ID.
    container=$(docker run -d --rm --network=host --label nyadb.fixture=kwdb \
        --name "nyadb-kwdb-$mode-${work##*/}" --entrypoint /bin/sh "$image" -ceu '
        k=/kaiwudb/bin/kwbase
        if [ "$1" = secure ]; then
            cert() { "$k" cert "$@" --certs-dir=/tmp/certs --ca-key=/tmp/ca.key; }
            cert create-ca
            cert create-node 127.0.0.1 localhost
            cert create-client root
            cert create-client nyadb_it
            auth=--certs-dir=/tmp/certs
        else
            auth=--insecure
        fi
        exec "$k" start-single-node "$auth" --store=/tmp/kwdb-store \
            --listen-addr="127.0.0.1:$2" --http-addr="127.0.0.1:$3"
    ' fixture "$mode" "$port" "$http")

    sql=(docker exec -i "$container" "$kwbase" sql --host="127.0.0.1:$port" --database=defaultdb)
    if [[ $mode == secure ]]; then
        sql+=(--certs-dir=/tmp/certs)
    else
        sql+=(--insecure)
    fi
    deadline=$((SECONDS + 90))
    until "${sql[@]}" -e "SELECT version()" </dev/null >"$work/version" 2>/dev/null; do
        if (( SECONDS >= deadline )) || [[ $(docker inspect -f '{{.State.Running}}' "$container" 2>/dev/null) != true ]]; then
            echo "KWDB $mode fixture failed to start" >&2
            exit 1
        fi
        sleep 1
    done
    grep 'KaiwuDB 3.3.0 ' "$work/version" | tee "$out/$mode-version.txt"

    if [[ $mode == secure ]]; then
        for file in ca.crt client.nyadb_it.crt client.nyadb_it.key; do
            docker cp "$container:/tmp/certs/$file" "$work/"
        done
        chmod 600 "$work/client.nyadb_it.key"
        password="Ny9!$(python3 -c 'import secrets; print(secrets.token_hex(14))')"
        # Send the random password only on stdin and to the test process.
        if ! printf "CREATE USER nyadb_it WITH PASSWORD '%s';\n" "$password" | "${sql[@]}" >/dev/null 2>&1; then
            echo 'KWDB fixture user creation failed' >&2
            exit 1
        fi
        "${sql[@]}" -e "CREATE TABLE public.records(id INT PRIMARY KEY, note STRING);
            INSERT INTO public.records VALUES(1,'alpha'),(2,'beta');
            GRANT ALL ON TABLE public.records TO nyadb_it;" >/dev/null
        NYADB_KWDB_SECURE_IT=1 NYADB_KWDB_SECURE_PORT="$port" NYADB_KWDB_CERT_DIR="$work" \
            NYADB_KWDB_SECURE_PASSWORD="$password" \
            go test "${race[@]}" ./internal/services/dbruntime -run '^TestKWDB' -count=1 -timeout=240s -v \
            2>&1 | tee "$out/secure-verification.log"
    else
        "${sql[@]}" -e "CREATE TABLE public.records(id INT PRIMARY KEY, note STRING, amount DECIMAL(20,4));
            INSERT INTO public.records VALUES(1,'alpha'),(2,'beta');" >/dev/null
        NYADB_KWDB_IT=1 NYADB_KWDB_PORT="$port" NYADB_KWDB_PASSWORD='' \
            NYADB_KWDB_VISUAL_DIR="$out/ui" \
            go test "${race[@]}" -p=1 ./internal/services/engines ./internal/services/dbruntime ./internal/ui/shell \
            -run '^TestKWDB' -count=1 -timeout=240s -v 2>&1 | tee "$out/insecure-verification.log"
    fi
)

case ${1:-all} in
    all) verify insecure; verify secure ;;
    --secure) verify secure ;;
    --insecure) verify insecure ;;
    *) echo "usage: $0 [--secure|--insecure]" >&2; exit 2 ;;
esac
