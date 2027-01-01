"""Recompute a bounded report range, publish it in a single transaction."""
import argparse
import json
from collections import defaultdict
from dataclasses import asdict
from datetime import datetime
from itertools import groupby
from pathlib import Path

from analyze import db, save
from weekly import DAY, Request, allocate, calibrate, rate_at, windows


def work_sql(start, end):
    # Match headers by ID within the account before merging time series.
    # Aggregate duplicates before joining so retries cannot multiply requests.
    return f"""
    WITH eligible AS (
        SELECT id FROM accounts WHERE platform='openai' AND type IN ('oauth','setup-token')
          AND quota_dimension='global'
    ), headers AS (
        SELECT account_id,request_id,min(observed_at) t
        FROM codex_quota_observations
        WHERE observed_at>=to_timestamp({start}) AND observed_at<to_timestamp({end})
          AND source='header' AND request_id IS NOT NULL AND request_id<>''
        GROUP BY 1,2 HAVING min(observed_at)=max(observed_at)
    ), stream AS (
        SELECT l.account_id,l.created_at ts,0 ord,
          CASE WHEN abs(extract(epoch FROM h.t-l.created_at))<300 THEN h.t ELSE l.created_at END matched,
          json_build_array(l.user_id,coalesce(nullif(l.upstream_model,''),l.model)
            ||CASE WHEN l.service_tier IN ('priority','fast','ultrafast') THEN ' / '||l.service_tier ELSE '' END
            ||CASE WHEN l.long_context_billing_applied THEN ' / long' ELSE '' END,
            l.input_tokens,l.output_tokens,l.cache_read_tokens,l.cache_creation_tokens) payload
        FROM usage_logs l JOIN eligible e ON e.id=l.account_id
        LEFT JOIN headers h ON h.account_id=l.account_id AND h.request_id=l.request_id
        WHERE l.created_at>=to_timestamp({start}) AND l.created_at<to_timestamp({end})
          AND coalesce(l.billing_mode,'') NOT IN ('image','video')
          AND coalesce(nullif(l.upstream_model,''),l.model) NOT ILIKE '%spark%'
          AND (l.input_tokens>0 OR l.output_tokens>0 OR l.cache_read_tokens>0 OR l.cache_creation_tokens>0)
        UNION ALL
        SELECT account_id,observed_at,1,observed_at,json_build_array(used_pct,event)
        FROM quota.readings(to_timestamp({start})) r JOIN eligible e ON e.id=r.account_id
        WHERE observed_at<to_timestamp({end})
        UNION ALL
        SELECT account_id,boundary,1,boundary,json_build_array(0,'probe')
        FROM quota.value_probes CROSS JOIN LATERAL (VALUES(started),(ended)) b(boundary)
        WHERE boundary>=to_timestamp({start}) AND boundary<to_timestamp({end})
    ), history AS (
        SELECT account_id,effective_at,lead(effective_at) OVER
          (PARTITION BY account_id ORDER BY effective_at) until_ts,tier,
          CASE WHEN source='initial' THEN recorded_at END inferred_until
        FROM quota.tiers
    )
    SELECT json_build_array(s.account_id,extract(epoch FROM s.ts),ord,
      coalesce(tier,'unknown'),extract(epoch FROM inferred_until),payload,
      extract(epoch FROM CASE WHEN matched>=effective_at AND (until_ts IS NULL OR matched<until_ts)
                              THEN matched ELSE ts END))
    FROM stream s LEFT JOIN history h ON h.account_id=s.account_id AND ts>=h.effective_at
        AND (until_ts IS NULL OR ts<h.until_ts)
    ORDER BY s.account_id,CASE WHEN matched>=effective_at AND (until_ts IS NULL OR matched<until_ts)
                               THEN matched ELSE ts END,ord;
    """


def collect(rows):
    inferred = {}

    def events(records):
        for account, ts, obs, tier, cutoff, payload, matched in records:
            if cutoff:
                inferred[account] = cutoff
            if obs:
                yield ts, tier, None, payload[0], payload[1]
            else:
                user, model, *tokens = payload
                r = Request(ts, user, model, tuple(max(0, x or 0)/1e6 for x in tokens))
                yield matched, tier, r, None, False

    result = []
    for account, records in groupby(map(json.loads, rows), key=lambda r: r[0]):
        result.extend(windows(account, events(records)))
    return result, inferred


def aggregate(data, inferred, rates, start, end):
    # Quarter-hour alignment also supports half- and quarter-hour time zones.
    groups = defaultdict(lambda: [0, 0., 0., 0., 0., [0.] * 4, [0.] * 4])
    for w in data:
        # allocate emits one row per request in order, plus zero-count residuals.
        requests = iter(w.work)
        for ts, user, model, segment, basis, count, raw, eq in allocate(w, rates):
            request = next(requests) if count else None
            if not start <= ts < end:
                continue
            rate_start, rate = rate_at(rates, w.tier, request, w.account) if request else (None, None)
            prediction = rate.predict(request.tokens) if rate else None
            key = (int(ts//900)*900, w.account, user, w.tier, model, segment, basis,
                   ts < inferred.get(w.account, 0), rate_start,
                   (eq is not None, prediction is not None, bool(rate and rate.mix)))
            row = groups[key]
            row[0] += count
            row[1] = None if raw is None else row[1] + raw
            row[2] = None if eq is None else row[2] + eq
            row[3] = None if prediction is None else row[3] + prediction / 100
            row[4] = None if prediction is None else row[4] + sum(request.tokens)
            if prediction is not None:
                for i, tokens in enumerate(request.tokens):
                    row[5][i] += tokens
                    if not rate.mix:
                        row[6][i] += tokens * rate.beta[i] / 100
            if prediction is None or rate.mix:
                row[6] = None
    return [[*k[:-1], *v] for k, v in groups.items()]


def publish(rows, rates, start, end, event_id, reason, retention):
    factors = [[*key, ts, asdict(rate) if rate else None]
               for key, periods in rates.items() for ts, rate in periods]
    payload = json.dumps(factors, allow_nan=False).encode().hex()
    sql = f"""
    BEGIN;
    SELECT pg_advisory_xact_lock(257,1);
    INSERT INTO quota.runs(starts,ends,event_id,reason,factors)
    VALUES(to_timestamp({start}),to_timestamp({end}),{event_id},'{reason}',
           convert_from(decode('{payload}','hex'),'UTF8')::jsonb);
    """
    version = "currval('quota.runs_id_seq')"
    scope = f"bucket>=to_timestamp({start}) AND bucket<to_timestamp({end}) AND superseded_by IS NULL"
    if reason == 'refresh':
        sql += f"DELETE FROM quota.hourly WHERE {scope};"
    else:
        sql += f"UPDATE quota.hourly SET superseded_by={version} WHERE {scope};"
    for i in range(0, len(rows), 500):
        sql += save('hourly(run_id,bucket,account_id,user_id,tier,model,segment,basis,inferred,model_segment,requests,native,equivalent,predicted_native,priced_mtokens,token_mix,token_native)',
                    f"""{version},to_timestamp((a->>0)::float8),(a->>1)::bigint,(a->>2)::bigint,
                    a->>3,a->>4,to_timestamp((a->>5)::float8),a->>6,(a->>7)::boolean,
                    to_timestamp((a->>8)::float8),(a->>9)::int,(a->>10)::float8,(a->>11)::float8,
                    (a->>12)::float8,(a->>13)::float8,ARRAY(SELECT jsonb_array_elements_text(a->14)::float8),
                    CASE WHEN jsonb_typeof(a->15)='array' THEN ARRAY(SELECT jsonb_array_elements_text(a->15)::float8) END""", rows[i:i+500])
    sql += f"""
    DELETE FROM quota.hourly WHERE bucket<to_timestamp({retention});
    DELETE FROM quota.runs r WHERE computed_at<now()-interval '1 day'
      AND NOT EXISTS (SELECT 1 FROM quota.hourly WHERE run_id=r.id)
      AND NOT EXISTS (SELECT 1 FROM quota.hourly WHERE superseded_by=r.id)
      AND id<>{version};
    COMMIT;
    """
    db(sql)


def run(since=None, until=None):
    now, days, last, event_id, correction = json.loads(db("""
    WITH prev AS (SELECT ends,event_id FROM quota.runs WHERE reason<>'replay' ORDER BY id DESC LIMIT 1)
    SELECT json_build_array(floor(extract(epoch FROM now()))-90,(SELECT days FROM quota.policy),
      (SELECT extract(epoch FROM ends) FROM prev),coalesce(max(id),0),
      extract(epoch FROM min(effective_at) FILTER(WHERE source='manual'
        AND id>coalesce((SELECT event_id FROM prev),0))))
    FROM quota.tier_events;
    """)[0])
    retention = int((now-days*DAY)//900)*900
    end = min(now, until or now)
    reason = 'replay' if since else 'correction' if correction else 'refresh'
    start = since if since else min(now-7*DAY, last or retention, correction or now)
    start = max(retention, int(start//900)*900)
    if end <= start:
        raise ValueError('outside the retained observation period')
    # Load the same context for every refresh within a UTC day. A replay must
    # not advance the incremental processing cursor.
    data, inferred = collect(db(work_sql(max(retention, int(start//DAY)*DAY-2*DAY),
                                        min(now,end+DAY)), stream=True))
    rates = calibrate(data)
    rows = aggregate(data, inferred, rates, start, end)
    publish(rows, rates, start, end, event_id, reason, retention)
    print(f'{reason}: {len(data)} windows, {len(rows)} aggregates')


def timestamp(value):
    dt = datetime.fromisoformat(value)
    if not dt.tzinfo or dt.timestamp() % 900:
        raise argparse.ArgumentTypeError('include offset, aligned to a quarter hour')
    return int(dt.timestamp())


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('--tick', action='store_true')
    parser.add_argument('--since', type=timestamp)
    parser.add_argument('--until', type=timestamp)
    args = parser.parse_args()
    if args.until and not args.since:
        parser.error('--until requires --since')
    if args.tick:
        db(Path(__file__).with_name('tick.sql').read_text())
    run(args.since, args.until)
