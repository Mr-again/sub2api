#!/bin/sh
set -eu
cd "$(dirname "$0")"
python3 -B -m unittest
cat ../../backend/migrations/253_codex_quota_observations.sql install.sql | docker exec -i sub2api-postgres sh -c 'psql -Xq -1 -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -f -'
install -d -m 750 /opt/sub2api/quota
install -m 640 analyze.py tick.sql /opt/sub2api/quota/
python3 analyze.py --tick
python3 analyze.py
cat >/etc/cron.d/sub2api-quota <<'CRON'
*/5 * * * * root /usr/bin/flock -n /run/sub2api-quota-fit.lock /usr/bin/python3 /opt/sub2api/quota/analyze.py --tick
17 2 * * * root /usr/bin/flock -n /run/sub2api-quota-fit.lock /usr/bin/python3 /opt/sub2api/quota/analyze.py
CRON
chmod 644 /etc/cron.d/sub2api-quota
