#!/usr/bin/env bash
# 恢复演练：把备份恢复到一个临时库，校验迁移版本与核心表行数，
# 然后删除临时库。不会触碰生产库 metaweave。
# 用法：restore.sh <backup.dump> [target_db]
set -euo pipefail

FILE=${1:?用法：restore.sh <backup.dump> [target_db]}
TARGET_DB=${2:-metaweave_restore_check}
CONTAINER=${CONTAINER:-metaweave-postgres}

if [ ! -f "$FILE" ]; then
  echo "恢复失败：备份文件不存在：$FILE" >&2
  exit 1
fi
if ! [[ "$TARGET_DB" =~ ^[a-z_][a-z0-9_]*$ ]]; then
  echo "恢复失败：目标库名不合法：$TARGET_DB" >&2
  exit 1
fi
if [ "$TARGET_DB" = "metaweave" ] || [ "$TARGET_DB" = "metaweave_test" ]; then
  echo "恢复失败：拒绝覆盖业务库，请使用临时库名" >&2
  exit 1
fi

echo "校验备份文件……"
docker exec -i "$CONTAINER" pg_restore --list < "$FILE" >/dev/null

echo "创建临时库 $TARGET_DB ……"
docker exec "$CONTAINER" psql -U postgres -v ON_ERROR_STOP=1 -c "DROP DATABASE IF EXISTS \"$TARGET_DB\"" >/dev/null
docker exec "$CONTAINER" psql -U postgres -v ON_ERROR_STOP=1 -c "CREATE DATABASE \"$TARGET_DB\"" >/dev/null

cleanup() {
  docker exec "$CONTAINER" psql -U postgres -c "DROP DATABASE IF EXISTS \"$TARGET_DB\"" >/dev/null 2>&1 || true
}
trap cleanup EXIT

docker cp "$FILE" "$CONTAINER":/tmp/metaweave-restore.dump
docker exec "$CONTAINER" pg_restore -U postgres --no-owner --exit-on-error \
  -d "$TARGET_DB" /tmp/metaweave-restore.dump
docker exec "$CONTAINER" rm -f /tmp/metaweave-restore.dump

# 关键校验：迁移版本与核心表行数必须与备份库一致。
version=$(docker exec "$CONTAINER" psql -U postgres -d "$TARGET_DB" -tAc \
  "select coalesce(max(version_id),0) from goose_db_version")
src_version=$(docker exec "$CONTAINER" psql -U postgres -d metaweave -tAc \
  "select coalesce(max(version_id),0) from goose_db_version")
if [ "$version" != "$src_version" ]; then
  echo "恢复校验失败：迁移版本 $version != 源库 $src_version" >&2
  exit 1
fi

check_table() {
  local table=$1
  local target_count source_count
  target_count=$(docker exec "$CONTAINER" psql -U postgres -d "$TARGET_DB" -tAc "select count(*) from $table")
  source_count=$(docker exec "$CONTAINER" psql -U postgres -d metaweave -tAc "select count(*) from $table")
  if [ "$target_count" != "$source_count" ]; then
    echo "恢复校验失败：$table 行数 $target_count != 源库 $source_count" >&2
    exit 1
  fi
  echo "  $table: $target_count 行（一致）"
}

echo "恢复校验：迁移版本 $version"
for table in mw_resource mw_resource_table mw_field mw_audit mw_metadata_revision; do
  check_table "$table"
done

echo "恢复演练通过：$FILE → $TARGET_DB（临时库已清理）"
