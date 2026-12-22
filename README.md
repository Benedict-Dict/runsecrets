# runsecrets

Loads a mounted secret file into the environment of a Docker container and starts your app, so secrets stay out of `docker inspect`, the Compose config and the image.

The app reads ordinary environment variables and needs no code changes. runsecrets is one static binary with no dependencies, works in images without a shell, and replaces itself with your command, so signals and exit codes work as usual.

## Quick start

Build the image from a clone of this repository:

```bash
docker build -t runsecrets:local .
```

Each release also publishes it for amd64 and arm64 to the GitHub Container Registry as `ghcr.io/<owner>/<repository>:vX.Y.Z`. The exact name is in the release notes. Use it instead of `runsecrets:local` in the examples below.

Put the secrets in a file next to your `compose.yaml`, for example `.env.app`:

```sh
API_KEY=my-key
DB_PASSWORD='pa$word'
```

> **Do not name it exactly `.env`.** Compose reads that file by itself, expands `$` in it, and can print parts of your secrets in warnings and errors. Any other name, such as `.env.app`, is left alone.

### Variant 1: you can change the Dockerfile

```dockerfile
FROM runsecrets:local AS runsecrets

FROM python:3.13-slim
COPY --from=runsecrets /runsecrets /runsecrets
COPY app.py /app.py
ENTRYPOINT ["/runsecrets"]
CMD ["python", "/app.py"]
```

```yaml
services:
  app:
    build: .
    secrets: [env]
secrets:
  env:
    file: ./.env.app
```

With plain Docker:

```bash
docker build -t myapp .
docker run -v "$PWD/.env.app:/run/secrets/env:ro" myapp
```

### Variant 2: you cannot change the image

Mount the binary from the runsecrets image. This needs Docker's [containerd image store](https://docs.docker.com/engine/storage/containerd/).

```yaml
services:
  db:
    image: postgres:17
    entrypoint: ["/runsecrets/runsecrets", "--", "docker-entrypoint.sh"]
    command: ["postgres"]
    secrets: [env]
    volumes:
      - { type: image, source: "runsecrets:local", target: /runsecrets }
secrets:
  env:
    file: ./.env.app
```

Overriding `entrypoint` makes Docker drop the image's `ENTRYPOINT` and `CMD`, so repeat both. To see them:

```bash
docker image inspect postgres:17 --format '{{json .Config.Entrypoint}} {{json .Config.Cmd}}'
```

With plain Docker, everything after the image name is the command:

```bash
docker run -v "$PWD/.env.app:/run/secrets/env:ro" \
  --mount type=image,source=runsecrets:local,target=/runsecrets \
  --entrypoint /runsecrets/runsecrets \
  postgres:17 -- docker-entrypoint.sh postgres
```

Both variants are ready to run in [examples](examples).

## Good to know

- **The file wins.** Values from the secret file replace variables that are already set in the image or in Compose.
- **`$` is literal.** `pa$$word` stays `pa$$word`, while Compose's `env_file` would expand it.
- **Healthchecks and `docker exec` do not get the secrets.** Run them through runsecrets as well, see [below](#healthchecks-and-docker-exec).
- **No file, no start.** If a source is missing, unreadable or malformed, the app does not start, and runsecrets exits with code 125 and says why. It cannot know which variables your app needs: an empty file only causes a warning.
- **File permissions matter on Linux.** The user inside the container must be able to read the file. For a container that runs as uid 1000, `chown 1000 .env.app && chmod 400 .env.app` works.
- **Variant 2 needs the original command.** Repeat the image's `ENTRYPOINT` and `CMD`, and check them again when you update the image.
- **Changes need a restart.** The file is read once, when the container starts.
- **It is not a vault.** See [What it protects](#what-it-protects).

### Healthchecks and `docker exec`

Docker starts these commands next to your app, so they do not inherit its environment. Put runsecrets in front of them:

```yaml
    healthcheck:
      test: ["CMD", "/runsecrets", "sh", "-c", "redis-cli -a \"$$REDIS_PASSWORD\" ping"]
```

```bash
docker exec mycontainer /runsecrets sh -c 'redis-cli -a "$REDIS_PASSWORD" ping'
```

In variant 2 the path is `/runsecrets/runsecrets`.

## Usage

```
runsecrets [options] [--] command [args...]
```

| Option | Meaning |
|---|---|
| `-f`, `--file PATH` | read a `.env` file (repeatable) |
| `-d`, `--dir PATH` | read a directory: file name = variable, contents = value (repeatable) |
| `--check` | print the variable names that would be set, never the values |
| `--version` | print the version |

Later sources override earlier ones, and all of them override variables that are already set. If a source is missing, unreadable or malformed, the command does not start. Errors show the path and line number, never the contents.

To see which variables a file provides, without their values:

```bash
docker run --rm -v "$PWD/.env.app:/run/secrets/env:ro" runsecrets:local --check
```

runsecrets exits with 125 if it fails itself, 126 if the command cannot be run and 127 if it is not found.

## Configuration

These variables are used only when neither `-f` nor `-d` is given:

| Variable | Meaning |
|---|---|
| `RUNSECRETS_FILE` | path to a `.env` file |
| `RUNSECRETS_DIR` | path to a directory with one file per variable |

If both are set, both are read and the directory wins. With nothing set, runsecrets reads `/run/secrets/env`.

### Another file name

```yaml
services:
  app:
    environment:
      RUNSECRETS_FILE: /run/secrets/my-app.env
    secrets: [my-app.env]
secrets:
  my-app.env:
    file: ./.env.app
```

### One file per secret

The file name is the variable name and the contents are its value. Compose puts every secret into `/run/secrets`, so point runsecrets at that directory:

```yaml
services:
  app:
    environment:
      RUNSECRETS_DIR: /run/secrets
    secrets: [API_KEY, DB_PASSWORD]
secrets:
  API_KEY:
    file: ./secrets/api_key.txt
  DB_PASSWORD:
    file: ./secrets/db_password.txt
```

One trailing newline is removed. Hidden files and subdirectories are skipped. A file whose name is not a valid variable name, such as `db-password`, is an error.

### File format

```sh
# comment
PLAIN=pa$$word#1          # a comment needs a space before "#"
SINGLE='taken literally'
DOUBLE="escapes: \n \r \t \" \\ \$"
MULTILINE="first line
second line"
```

`$` is never expanded, unlike in Compose's `env_file`. A password that contains ` #` or starts with a quote needs quotes around it.

- Single quotes have no escapes, so `'it\'s'` is an error. Use `"it's"`.
- In double quotes `\n` is a newline, so write a Windows path as `'C:\new'` or without quotes.
- `export NAME=value`, spaces around `=` and Windows line endings are accepted. If a name repeats, the last value wins.

## Portainer

Both variants work in Portainer stacks on a standalone Docker host. There are two places to keep the secrets.

**A file on the server.** Use its absolute path:

```yaml
secrets:
  env:
    file: /srv/myapp/.env.app
```

**Stack variables**, when you do not want a file on the server. Add `API_KEY` under *Environment variables* and pass it as a secret:

```yaml
services:
  app:
    environment:
      RUNSECRETS_DIR: /run/secrets
    secrets: [API_KEY]
secrets:
  API_KEY:
    environment: API_KEY
```

- Portainer stores stack variables in plain text in its own data volume, and anyone who can open the stack sees them.
- Compose skips a secret whose variable is empty. The app then starts without that variable.
- With `read_only: true` Compose refuses secrets that come from variables. Use a file.
- Compose expands `$` in stack variables before runsecrets sees them, so `pa$word` silently loses a part. Put such a value in single quotes: `'pa$word'`. Secrets from a file are not affected.

## What it protects

It prevents accidental leaks. The values are absent from:

- `docker inspect`
- `docker compose config`, unless the file is named `.env`
- `docker exec <container> env`
- image layers and metadata

It does not stop someone who has access to Docker or root on the host. They can read the mounted file or `/proc/1/environ`. The app can also log its own environment.

- Keep the secret file out of Git and out of the build context (`.gitignore`, `.dockerignore`).
- Restrict the file's permissions, but let the container user read it.
- With `secrets: { env: { environment: NAME } }`, Compose copies the value into the container's filesystem, so `docker commit` captures it. Prefer `file:`.

## Development

```bash
go vet ./...
go test -race ./...
go test ./internal/dotenv -run '^$' -fuzz FuzzParse -fuzztime 15s
./test/e2e.sh
```

`test/e2e.sh` builds the image and runs both variants, with Compose and with `docker run`. For each it checks that the app gets its secrets, that they are absent from `docker inspect`, `docker exec env`, `docker logs`, `docker compose config` and everything `docker commit` saves, and that `docker stop` ends the app cleanly with code 0. It also plants real leaks to prove that the checks notice them.

## Contributing

Report bugs and suggest ideas in an issue. To change the code, fork the repository, make the change in a branch, run the checks above and open a pull request. For anything larger than a small fix, open an issue first. Never put real secrets in issues, logs or tests.

## Project structure

- `cmd/runsecrets`: options, sources, starting the command
- `internal/dotenv`: `.env` parser
- `test/e2e.sh`: checks against real containers
- `examples`: both variants with fake values

## License

[MIT](LICENSE)
