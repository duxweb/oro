#!/usr/bin/env bash
# Run one command against fresh, socket-only servers. No existing service or
# data directory is used. Run as a non-root user with server tools on PATH.
set -euo pipefail
umask 077

if [[ $EUID -eq 0 ]]; then
  echo "Run as a non-root user." >&2
  exit 1
fi
if [[ -n "${PG_BINDIR:-}" ]]; then
  PATH="$PG_BINDIR:$PATH"
fi
for program in mysqld mysql initdb postgres pg_ctl psql; do
  command -v "$program" >/dev/null || { echo "Missing $program" >&2; exit 1; }
done

work="$(mktemp -d /tmp/oro-matrix.XXXXXXXX)"
mysql_pid=""
cleanup() {
  local rc=$?
  trap - EXIT INT TERM
  set +e
  if [[ -e "$work/pg/postmaster.pid" ]]; then
    pg_ctl -D "$work/pg" -m fast -w stop
  fi
  if [[ -n "$mysql_pid" ]]; then
    kill "$mysql_pid" 2>/dev/null
    wait "$mysql_pid" 2>/dev/null
  fi
  if [[ $rc -ne 0 ]]; then
    tail -n 30 "$work"/*.log 2>/dev/null
  fi
  if [[ ! -e "$work/pg/postmaster.pid" && ! -e "$work/mysql.pid" ]]; then
    rm -rf -- "$work"
  else
    echo "Server did not stop cleanly. Inspect $work" >&2
    rc=1
  fi
  exit "$rc"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

export LC_ALL=C
previous_home="$HOME"
export HOME="$work"
unset MYSQL_HOST MYSQL_UNIX_PORT MYSQL_PWD MYSQL_TEST_LOGIN_FILE PGSERVICE PGSERVICEFILE PGOPTIONS PGHOSTADDR
mysql_args=(--no-defaults --datadir="$work/mysql" --socket="$work/mysql.sock"
  --pid-file="$work/mysql.pid" --log-error="$work/mysql.log" --tmpdir="$work"
  --mysqlx=OFF --skip-networking --skip-log-bin --secure-file-priv=NULL)
mysqld "${mysql_args[@]}" --initialize-insecure
mysqld "${mysql_args[@]}" >"$work/mysql-start.log" 2>&1 &
mysql_pid=$!
mysql_client=(mysql --no-defaults --no-login-paths --protocol=SOCKET --socket="$work/mysql.sock" --user=root)
for ((i=0; i<150; i++)); do
  if "${mysql_client[@]}" -e 'SELECT 1' >/dev/null 2>&1; then break; fi
  kill -0 "$mysql_pid"
  sleep 0.2
done
"${mysql_client[@]}" -e 'SELECT VERSION(); CREATE DATABASE oro_matrix CHARACTER SET utf8mb4;'

initdb -D "$work/pg" -U oro --no-locale --encoding=UTF8 --auth-local=trust --auth-host=reject >"$work/initdb.log"
pg_ctl -D "$work/pg" -l "$work/postgres.log" -o "-k $work -c listen_addresses='' -p 5432" -w start
psql -X -w -v ON_ERROR_STOP=1 -h "$work" -p 5432 -U oro -d postgres -c 'SELECT version()' -c 'CREATE DATABASE oro_matrix'

export HOME="$previous_home"
export ORO_MYSQL_DSN="root@unix($work/mysql.sock)/oro_matrix?parseTime=true&multiStatements=false"
export ORO_PGSQL_DSN="host=$work port=5432 user=oro dbname=oro_matrix sslmode=disable"
if [[ $# -eq 0 ]]; then
  set -- go test -p 1 -count=1 ./driver/... ./extensions/...
fi
"$@"
