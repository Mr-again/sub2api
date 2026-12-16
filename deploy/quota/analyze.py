"""Daily quota analysis. Python standard library only. Run on the database host."""
import json
import random
import subprocess
from collections import Counter
from itertools import groupby
from pathlib import Path


def db(sql, stream=False):
    command = ['docker','exec','-i','sub2api-postgres','sh','-c',
               'exec psql -XqAt -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"']
    sql = "SET timezone='Asia/Shanghai'; SET statement_timeout='120s';\n" + sql
    if not stream:
        return subprocess.check_output(command, text=True, input=sql).splitlines()

    def lines():
        with subprocess.Popen(command, text=True, stdin=subprocess.PIPE, stdout=subprocess.PIPE) as proc:
            proc.stdin.write(sql)
            proc.stdin.close()
            yield from proc.stdout
            if proc.wait():
                raise RuntimeError("quota query failed")
    return lines()


def windows(points, progress=None):
    # Each reading owns work since the previous reading. A reset discards the
    # straddling interval, including any unfinished samples of all sizes.
    buckets = {}
    last = None
    pending = True
    for ts, pct, event, amounts in points:
        # Only an observed step gives a complete starting boundary after a gap.
        if event or last is None or ts-last > 6*3600:
            pending = True
            origin = pct
        last = ts
        if pending:
            pending = pct == origin
            buckets = {k: (ts, pct, Counter()) for k in ('1','5','10','hour','day')}
            if progress is not None:
                progress[:] = [0, ts]
            continue
        for kind,(start,base,work) in buckets.items():
            work.update(amounts)
            delta = pct-base
            if kind in ('hour','day'):
                duration = 3600 if kind == 'hour' else 86400
                if ts-start < duration:
                    continue
            elif delta < int(kind):
                continue
            yield kind,start,ts,delta,dict(work)
            buckets[kind] = ts,pct,Counter()
        if progress is not None:
            progress[:] = [pct-buckets['5'][1], ts]


def nnls(rows, names):
    # Coordinate descent on the Gram matrix. Reject near-collinear designs.
    n=len(names)
    gram=[[sum(x.get(a,0)*x.get(b,0) for x,y in rows) for b in names] for a in names]
    rhs=[sum(x.get(a,0)*y for x,y in rows) for a in names]
    lower=[[0.0]*n for _ in names]
    for i in range(n):
        for j in range(i+1):
            v=gram[i][j]-sum(lower[i][k]*lower[j][k] for k in range(j))
            if i==j:
                if v<=gram[i][i]*0.001:
                    return None
                lower[i][i]=v**0.5
            else:
                lower[i][j]=v/lower[j][j]
    beta=[0.0]*n
    for _ in range(500):
        change=0
        for i in range(n):
            v=max(0,(rhs[i]-sum(gram[i][j]*beta[j] for j in range(n) if i!=j))/gram[i][i])
            change=max(change,abs(v-beta[i]))
            beta[i]=v
        if change<1e-9:
            return beta


def fit(rows):
    # Only disjoint 5-point windows. Reserve the last 20% chronologically.
    counts=Counter(m for x,y in rows for m in x if x[m]>=sum(x.values())*.05)
    names=sorted(m for m in counts if counts[m]>=8)
    if not names:
        return []
    clean=[(x,y) for x,y in rows if sum(x.values())>0 and
           sum(x.get(m,0) for m in names)>=.98*sum(x.values())]
    split=len(clean)*4//5
    if split<max(12,3*len(names)):
        return []
    train,test=clean[:split],clean[split:]
    beta=nnls(train,names)
    if not beta:
        return []
    err=sum(abs(sum(x.get(m,0)*b for m,b in zip(names,beta))-y)
            for x,y in test)/sum(y for x,y in test)
    rng=random.Random(42)
    draws=[nnls(rng.choices(train,k=len(train)),names) for _ in range(100)]
    results=[]
    for i,m in enumerate(names):
        vals=sorted(b[i] for b in draws if b)
        if len(vals)<80 or vals[2]<=0 or beta[i]<=0:
            continue
        results.append([m,sum(m in x for x,y in train),beta[i],vals[2],vals[-3],err])
    return results


def save(table, columns, data):
    # SQL literal via hex so even an arbitrary upstream model name is safe.
    if not data:
        return ''
    payload=json.dumps(data).encode().hex()
    return ("INSERT INTO quota."+table+" SELECT "+columns+
            " FROM jsonb_array_elements(convert_from(decode('"+payload+
            "','hex'),'UTF8')::jsonb) AS a;\n")


def analyze(tick=False):
    if not tick:
        db("""
    DELETE FROM codex_quota_observations WHERE observed_at<now()-make_interval(days=>(SELECT days FROM quota.policy));
    DELETE FROM quota.samples WHERE starts<now()-make_interval(days=>(SELECT days FROM quota.policy));
    DELETE FROM quota.fits WHERE day<current_date-(SELECT days FROM quota.policy);
    """)
    # One time-ordered merge, no per-request lookups or raw prompts.
    # Reuse the daily window boundaries, including across midnight.
    start = "current_date-30"
    if tick:
        start = "current_date-2"
    rows=db(f"""
    WITH data AS (
      SELECT account_id,observed_at ts,1 ord,used_pct,event,NULL::text m,NULL::numeric units
      FROM quota.readings({start})
      UNION ALL
      SELECT account_id,created_at,0,NULL,NULL,model,units FROM quota.work WHERE created_at>={start}
    ) SELECT json_build_array(account_id,extract(epoch from ts),ord,used_pct,event,m,units)
    FROM data WHERE ts<now()-interval '90 seconds' ORDER BY account_id,ts,ord;
    """, stream=True)

    def readings(group):
        work=Counter()
        for account,ts,obs,pct,event,model,value in group:
            if obs:
                yield ts,pct,event,work
                work=Counter()
            elif value is None:
                work['__unpriced__'] += 1
            elif value:
                work[model]+=value

    samples=[]
    progress=[]
    for account,group in groupby(map(json.loads,rows),key=lambda r:r[0]):
        state=[]
        for w in windows(readings(group),state):
            if not tick or w[0] in ('1','5'):
                samples.append([account,*w])
        if state:
            progress.append([account,*state])
    training=[(x,y) for a,k,start,end,y,x in sorted(samples,key=lambda s:s[3])
              if k=='5' and 5<=y<=8 and end-start<=86400 and x and '__unpriced__' not in x]
    fits=[] if tick else fit(training)
    sql="BEGIN; DELETE FROM quota.samples WHERE starts>=current_date-30; DELETE FROM quota.fits WHERE day=current_date;\n"
    if tick:
        sql="BEGIN; DELETE FROM quota.samples WHERE ends>=current_date-2 AND kind IN ('1','5');\n"
    sql+="DELETE FROM quota.progress;\n"
    sql+=save('progress','(a->>0)::bigint,(a->>1)::float8,to_timestamp((a->>2)::float8)',progress)
    for i in range(0,len(samples),500):
        sql+=save('samples',"""(a->>0)::bigint,a->>1,to_timestamp((a->>2)::float8),
            to_timestamp((a->>3)::float8),(a->>4)::float8,a->5""",samples[i:i+500])
    sql+=save('fits',"""current_date,a->>0,(a->>1)::int,(a->>2)::float8,
        (a->>3)::float8,(a->>4)::float8,(a->>5)::float8""",fits)
    db(sql+"COMMIT;")
    print(f"{len(samples)} windows, {len(training)} candidate samples, {len(fits)} models")


if __name__=='__main__':
    import sys
    if '--tick' in sys.argv:
        db(Path(__file__).with_name('tick.sql').read_text())
        analyze(tick=True)
    else:
        analyze()
