#!/usr/bin/env bash
set -euo pipefail

# This script owns only the disposable container it creates. The image digest
# is pinned so the native verification remains reproducible across rounds.
IMAGE="apache/iotdb@sha256:b922fa40b8feb22f5985d51cf0cabd0a7756c256fac964981ff68d96cb0c1b72"
NAME="nyadb-iotdb-it-${USER:-user}-$$"
PORT="${NYADB_IOTDB_FIXTURE_PORT:-6667}"

fixture_owned=0

cleanup() {
	set +e
	if [ "$fixture_owned" = 1 ]; then
		docker rm -f "$NAME" >/dev/null 2>&1
	fi
}
trap cleanup EXIT

if ! (exec 3<>"/dev/tcp/127.0.0.1/${PORT}") 2>/dev/null; then
	docker rm -f "$NAME" >/dev/null 2>&1 || true
	docker run -d --network host --name "$NAME" "$IMAGE" >/dev/null
	fixture_owned=1
fi

for _ in $(seq 1 90); do
	if (exec 3<>"/dev/tcp/127.0.0.1/${PORT}") 2>/dev/null; then
		exec 3>&-
		break
	fi
	sleep 1
done
if ! (exec 3<>"/dev/tcp/127.0.0.1/${PORT}") 2>/dev/null; then
	echo "IoTDB fixture did not become reachable on port ${PORT}" >&2
	exit 1
fi
exec 3>&-

NYADB_IOTDB_IT=1 NYADB_IOTDB_HOST="${NYADB_IOTDB_HOST:-127.0.0.1}" NYADB_IOTDB_PORT="$PORT" \
	go test ./internal/services/iotdb -run TestNativeIoTDBRoundTrip -count=1 -v
