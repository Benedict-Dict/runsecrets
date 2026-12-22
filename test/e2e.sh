#!/usr/bin/env bash
# Runs both variants, with Compose and with plain Docker, against real containers.
# Needs Docker with the containerd image store. Removes everything it creates.
set -euo pipefail
cd "$(dirname "$0")/.."

id="runsecrets-e2e-$$"
app="$id-app"
env_file="$PWD/examples/example.env"
key='fake-key-with-$dollar-and-#hash'
password='fake-password'
failed=0
tmp=$(mktemp -d)

cleanup() {
  docker compose --progress quiet -p "$id-3" -f "$tmp/vars.yaml" down -v -t 1
  docker compose --progress quiet -p "$id-1" -f examples/dockerfile/compose.yaml down -v --rmi local -t 1
  docker compose --progress quiet -p "$id-2" -f examples/image-mount/compose.yaml down -v -t 1
  docker ps -aq --filter "name=$id" | xargs docker rm -fv
  docker volume rm "$id-vol"
  docker rmi "$id-snapshot" "$app"
  rm -r "$tmp"
} >/dev/null 2>&1
trap 'cleanup || true' EXIT

expect() { # description, expected, actual
  if [ "$2" = "$3" ]; then
    echo "  ok    $1"
  else
    echo "  FAIL  $1: expected '$2', got '$3'"
    failed=1
  fi
}

leaks() { # command whose output must not contain a secret; an empty output is not a pass
  "$@" >"$tmp/output" 2>&1 || { echo "command failed"; return; }
  [ -s "$tmp/output" ] || { echo "no output"; return; }
  if LC_ALL=C grep -qaF -e "$key" -e "$password" "$tmp/output"; then echo yes; else echo no; fi
}

# docker commit saves the container's files and its config, so check both in full.
committed() {
  docker export "$1"
  docker commit "$1" "$id-snapshot" >/dev/null
  docker image inspect "$id-snapshot"
  docker rmi "$id-snapshot" >/dev/null
}

wait_for() { # command; up to 30 s
  for _ in $(seq 60); do "$@" >/dev/null 2>&1 && return; sleep 0.5; done
  echo "  timed out: $*"
  return 1
}

app_ready() { docker logs "$1" 2>&1 | grep -q 'API_KEY has'; }

app_works() {
  wait_for app_ready "$1" || true
  docker exec "$1" cat /proc/1/environ | tr '\0' '\n' | grep -cxF "API_KEY=$key" || true
}

db_login() { # Postgres trusts localhost, so connect through the container address
  docker exec -e PGPASSWORD="$2" "$1" \
    sh -c 'psql -h "$(hostname -i)" -U postgres -Atc "select 1"' 2>/dev/null || true
}

db_works() {
  wait_for docker exec "$1" pg_isready -h 127.0.0.1 || true
  [ -z "$(db_login "$1" wrong)" ] || { echo "accepts any password"; return; }
  db_login "$1" "$password"
}

check() { # title, container, function that prints 1 if the app got its secrets
  echo "$1"
  expect "app gets the secrets" 1 "$("$3" "$2")"
  expect "leak in docker inspect" no "$(leaks docker inspect "$2")"
  expect "leak in docker exec env" no "$(leaks docker exec "$2" env)"
  expect "leak in docker logs" no "$(leaks docker logs "$2")"
  expect "leak in docker commit" no "$(leaks committed "$2")"
  docker stop -t 10 "$2" >/dev/null
  expect "exit code after docker stop" 0 "$(docker inspect "$2" -f '{{.State.ExitCode}}')"
}

docker build -q -t runsecrets:local . >/dev/null
docker build -q -t "$app" examples/dockerfile >/dev/null

echo "control: the checks notice a real leak"
docker run -d --name "$id-control" -e "API_KEY=$key" --entrypoint sh "$app" \
  -c 'echo "$API_KEY"; sleep 60' >/dev/null
docker run --name "$id-planted" -v "$env_file:/run/secrets/env:ro" "$app" \
  sh -c 'echo "$API_KEY" >/tmp/leak' >/dev/null
wait_for sh -c "docker logs $id-control | grep -q fake" || true
expect "leak in docker inspect" yes "$(leaks docker inspect "$id-control")"
expect "leak in docker exec env" yes "$(leaks docker exec "$id-control" env)"
expect "leak in docker logs" yes "$(leaks docker logs "$id-control")"
expect "leak in docker commit" yes "$(leaks committed "$id-planted")"
expect "failed command is not a pass" "command failed" "$(leaks docker inspect "$id-missing")"

docker compose --progress quiet -p "$id-1" -f examples/dockerfile/compose.yaml up -d --build --quiet-build >/dev/null
expect "leak in docker compose config" no \
  "$(leaks docker compose -f examples/dockerfile/compose.yaml config)"
check "variant 1, Compose" "$id-1-app-1" app_works

docker run -d --name "$id-run1" -v "$env_file:/run/secrets/env:ro" "$app" >/dev/null
check "variant 1, docker run" "$id-run1" app_works

docker compose --progress quiet -p "$id-2" -f examples/image-mount/compose.yaml up -d >/dev/null
expect "leak in docker compose config" no \
  "$(leaks docker compose -f examples/image-mount/compose.yaml config)"
check "variant 2, Compose" "$id-2-db-1" db_works

docker run -d --name "$id-run2" -v "$env_file:/run/secrets/env:ro" \
  --mount type=image,source=runsecrets:local,target=/runsecrets \
  --entrypoint /runsecrets/runsecrets postgres:17 -- docker-entrypoint.sh postgres >/dev/null
check "variant 2, docker run" "$id-run2" db_works

echo "sources"
expect "custom file name" "$key" "$(docker run --rm -v "$env_file:/run/secrets/my-app.env:ro" \
  -e RUNSECRETS_FILE=/run/secrets/my-app.env "$app" printenv API_KEY)"
# A volume keeps Linux ownership, which Docker Desktop hides for bind mounts.
docker run --rm -u 0 -v "$id-vol:/s" --entrypoint sh "$app" -c \
  'mkdir /s/dir; printf "from-file\n" >/s/dir/TOKEN; echo A=1 >/s/private; chmod 600 /s/private'
expect "directory with one file per variable" from-file "$(docker run --rm -v "$id-vol:/s:ro" \
  -e RUNSECRETS_DIR=/s/dir "$app" printenv TOKEN)"
refuses() { # title, expected message, docker run arguments; the app must not start
  local code=0
  docker run --rm "${@:3}" echo STARTED >"$tmp/output" 2>&1 || code=$?
  expect "$1: exit code" 125 "$code"
  expect "$1: message" 1 "$(grep -c "^runsecrets: .*$2" "$tmp/output" || true)"
  expect "$1: app started" 0 "$(grep -c STARTED "$tmp/output" || true)"
}
refuses "missing file" 'is the secret mounted' "$app"
refuses "unreadable file" 'uid 1000' -v "$id-vol:/s:ro" -e RUNSECRETS_FILE=/s/private "$app"

echo "daily use"
docker run --rm -u 0 -v "$id-vol:/s" --entrypoint sh "$app" -c 'echo API_KEY=old >/s/changing'
docker run -d --name "$id-restart" -v "$id-vol:/s:ro" -e RUNSECRETS_FILE=/s/changing "$app" >/dev/null
wait_for app_ready "$id-restart" || true
docker run --rm -u 0 -v "$id-vol:/s" --entrypoint sh "$app" -c 'echo API_KEY=new >/s/changing'
docker restart -t 5 "$id-restart" >/dev/null
expect "restart reads the new value" new \
  "$(docker exec "$id-restart" /runsecrets printenv API_KEY)"
expect "docker exec without runsecrets has no secrets" "" \
  "$(docker exec "$id-restart" printenv API_KEY || true)"
expect "--check through an image" "API_KEY POSTGRES_PASSWORD" \
  "$(docker run --rm -v "$env_file:/run/secrets/env:ro" "$app" --check | xargs)"
# The runsecrets image is built from scratch, so there is no shell to help.
expect "image without a shell" "API_KEY POSTGRES_PASSWORD" \
  "$(docker run --rm -v "$env_file:/run/secrets/env:ro" runsecrets:local /runsecrets --check | xargs)"

cat >"$tmp/vars.yaml" <<EOF
services:
  app:
    image: $app
    environment:
      RUNSECRETS_DIR: /run/secrets
    secrets: [API_KEY]
    healthcheck:
      test: ["CMD", "/runsecrets", "sh", "-c", "test -n \"\$\$API_KEY\""]
      interval: 1s
secrets:
  API_KEY:
    environment: API_KEY
EOF
API_KEY="$key" docker compose --progress quiet -p "$id-3" -f "$tmp/vars.yaml" up -d --wait --wait-timeout 30 >/dev/null || true
expect "Compose variables as secrets, healthcheck" healthy \
  "$(docker inspect "$id-3-app-1" -f '{{.State.Health.Status}}')"
expect "Compose variables as secrets, value" 1 "$(app_works "$id-3-app-1")"
expect "leak in docker inspect" no "$(leaks docker inspect "$id-3-app-1")"

[ "$failed" = 0 ] && echo "all checks passed"
exit "$failed"
