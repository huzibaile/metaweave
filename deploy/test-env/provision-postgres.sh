#!/usr/bin/env bash
# Provision the S0 test PostgreSQL instance with Docker.
#
# Idempotent: re-running keeps the existing volume, secrets, roles and databases.
# Secrets are generated on the server and never printed or committed.
#
# Topology note: the database listens on the loopback interface only.
set -euo pipefail

CONTAINER="${CONTAINER:-metaweave-postgres}"
VOLUME="${VOLUME:-metaweave-pgdata}"
PORT="${PORT:-5432}"
IMAGE="${IMAGE:-postgres:17}"
SECRET_DIR="${SECRET_DIR:-$HOME/metaweave/secrets}"
DEV_DB="${DEV_DB:-metaweave}"
TEST_DB="${TEST_DB:-metaweave_test}"

mkdir -p "$SECRET_DIR"
chmod 700 "$SECRET_DIR"

generate_secret() {
  local name="$1"
  local file="$SECRET_DIR/$name"
  if [[ ! -s "$file" ]]; then
    openssl rand -hex 24 >"$file"
    chmod 600 "$file"
  fi
}

generate_secret superuser.password
generate_secret app.password
generate_secret migrate.password

SUPERUSER_PASSWORD="$(cat "$SECRET_DIR/superuser.password")"
APP_PASSWORD="$(cat "$SECRET_DIR/app.password")"
MIGRATE_PASSWORD="$(cat "$SECRET_DIR/migrate.password")"

if [[ -z "$(docker volume ls --quiet --filter "name=^${VOLUME}$")" ]]; then
  docker volume create "$VOLUME" >/dev/null
  echo "created volume $VOLUME"
fi

if [[ -z "$(docker ps --all --quiet --filter "name=^${CONTAINER}$")" ]]; then
  docker run --detach \
    --name "$CONTAINER" \
    --restart unless-stopped \
    --publish "127.0.0.1:${PORT}:5432" \
    --volume "${VOLUME}:/var/lib/postgresql/data" \
    --env POSTGRES_PASSWORD="$SUPERUSER_PASSWORD" \
    --env POSTGRES_INITDB_ARGS="--data-checksums" \
    --shm-size 256mb \
    "$IMAGE" >/dev/null
  echo "started container $CONTAINER"
else
  docker start "$CONTAINER" >/dev/null 2>&1 || true
  echo "reused container $CONTAINER"
fi

echo "waiting for PostgreSQL to accept connections"
for _ in $(seq 1 60); do
  if docker exec "$CONTAINER" pg_isready --username postgres >/dev/null 2>&1; then
    break
  fi
  sleep 2
done
docker exec "$CONTAINER" pg_isready --username postgres >/dev/null

psql_super() {
  docker exec --interactive "$CONTAINER" psql --username postgres --no-psqlrc --set ON_ERROR_STOP=1 "$@"
}

role_sql() {
  local role="$1" password="$2"
  cat <<SQL
DO \$\$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '${role}') THEN
    CREATE ROLE ${role} LOGIN;
  END IF;
END
\$\$;
ALTER ROLE ${role} WITH LOGIN PASSWORD '${password}' NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION;
SQL
}

role_sql metaweave_migrate "$MIGRATE_PASSWORD" | psql_super --dbname postgres >/dev/null
role_sql metaweave_app "$APP_PASSWORD" | psql_super --dbname postgres >/dev/null

for database in "$DEV_DB" "$TEST_DB"; do
  if [[ -z "$(psql_super --dbname postgres --tuples-only --no-align --command "SELECT 1 FROM pg_database WHERE datname='${database}'")" ]]; then
    psql_super --dbname postgres --command "CREATE DATABASE ${database} OWNER metaweave_migrate" >/dev/null
    echo "created database $database"
  else
    echo "reused database $database"
  fi
done

# 运行时角色权限：包安装会创建文档物理表（DDL），物理表还会
# 建到 mw_resource 的外键，所以应用角色需要 schema CREATE 与表 REFERENCES。
# 这是测试环境的有意取舍，生产应改为专用安装账号执行（见拓扑文档）。
for database in "$DEV_DB" "$TEST_DB"; do
  psql_super --dbname "$database" >/dev/null <<SQL
REVOKE ALL ON SCHEMA public FROM PUBLIC;
GRANT USAGE, CREATE ON SCHEMA public TO metaweave_app;
GRANT SELECT, INSERT, UPDATE, DELETE, REFERENCES ON ALL TABLES IN SCHEMA public TO metaweave_app;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO metaweave_app;
ALTER DEFAULT PRIVILEGES FOR ROLE metaweave_migrate IN SCHEMA public
  GRANT SELECT, INSERT, UPDATE, DELETE, REFERENCES ON TABLES TO metaweave_app;
ALTER DEFAULT PRIVILEGES FOR ROLE metaweave_migrate IN SCHEMA public
  GRANT USAGE, SELECT ON SEQUENCES TO metaweave_app;
SQL
done

umask 077
write_env() {
  local file="$1" database="$2" role="$3" password="$4"
  cat >"$file" <<ENV
METAWEAVE_DATABASE_URL=postgresql://${role}:${password}@127.0.0.1:${PORT}/${database}?sslmode=disable
METAWEAVE_HTTP_ADDR=127.0.0.1:8080
ENV
  chmod 600 "$file"
}

write_env "$SECRET_DIR/app.env" "$DEV_DB" metaweave_app "$APP_PASSWORD"
write_env "$SECRET_DIR/migrate.env" "$DEV_DB" metaweave_migrate "$MIGRATE_PASSWORD"
write_env "$SECRET_DIR/test.env" "$TEST_DB" metaweave_migrate "$MIGRATE_PASSWORD"

echo "provisioned:"
echo "  container   $CONTAINER (127.0.0.1:${PORT}, image ${IMAGE})"
echo "  volume      $VOLUME"
echo "  databases   $DEV_DB, $TEST_DB (owner metaweave_migrate)"
echo "  roles       metaweave_migrate (DDL, migrations), metaweave_app (DML only)"
echo "  secrets     $SECRET_DIR (0600, not printed)"
echo "  env files   app.env, migrate.env, test.env"
