type Sample = {
  kind: string
  account_id: number
  amounts: Record<string, number>
  pct: number
  starts: string
  ends: string
}
type Total = {
  inputs: number
  outputs: number
  reads: number
  writes: number
  cache_ratio: number | null
  write_ratio: number | null
  output_ratio: number | null
  cache_sale?: number | null
  write_sale?: number | null
  output_sale?: number | null
  sale: number | null
  unpriced: boolean
  account_id: number
  model: string
  billed: number
  tokens: number
  units: number
}
export type Inputs = {
  now?: string
  accounts: { id: number; name: string; progress: number | null }[] | null
  samples: Sample[] | null
  totals: Total[] | null
}

const sum = (values: number[]) => values.reduce((a, b) => a + b, 0)
const share = (s: Sample, m: string) =>
  (s.amounts[m] || 0) / sum(Object.values(s.amounts))

// Fit nonnegative slopes to disjoint 5-point samples. Require independent
// variation in the model mix; never substitute the fleet-wide coefficients.
function regress(samples: Sample[], models: string[]) {
  const x = models.map((m) => samples.map((s) => s.amounts[m] || 0))
  const dot = (a: number[], b: number[]) => sum(a.map((v, i) => v * b[i]))
  const gram = x.map((a) => x.map((b) => dot(a, b)))
  const rhs = x.map((a) =>
    dot(
      a,
      samples.map((s) => s.pct),
    ),
  )
  const beta = models.map(() => 0)
  for (let iteration = 0; iteration < 500; iteration++) {
    let change = 0
    for (let j = 0; j < models.length; j++) {
      if (!gram[j][j]) return null
      const v = Math.max(
        0,
        beta[j] + (rhs[j] - dot(gram[j], beta)) / gram[j][j],
      )
      change = Math.max(change, Math.abs(v - beta[j]))
      beta[j] = v
    }
    if (change < 1e-9) return beta.every((b) => b > 0) ? beta : null
  }
  return null
}

const day = 86400000
const price = (200 * 12) / 52 / 100
const median = (xs: number[]) => {
  const v = [...xs].sort((a, b) => a - b)
  return (v[Math.floor((v.length - 1) / 2)] + v[Math.floor(v.length / 2)]) / 2
}
function stable<T>(rows: T[], value: (r: T) => number) {
  if (rows.length < 5) return rows
  const mid = median(rows.map(value))
  const mad = median(rows.map((x) => Math.abs(value(x) - mid)))
  return rows.filter(
    (x) => Math.abs(value(x) - mid) <= Math.max(4.45 * mad, mid * 0.35),
  )
}

// Only compare disjoint, model-dominant steps. Three successive deviations
// against a stable baseline start a new calibration segment.
function changePoint(steps: Sample[], m: string) {
  const x = steps.filter((s) => share(s, m) >= 0.95)
  const rate = (s: Sample) => s.pct / s.amounts[m]
  let start = 0
  for (let i = 6; i + 2 < x.length; i++) {
    if (i - start < 6) continue
    const base = x.slice(Math.max(start, i - 24), i).map(rate)
    const mid = median(base),
      limit = Math.max(
        0.25 * mid,
        4.45 * median(base.map((v) => Math.abs(v - mid))),
      )
    const diff = x.slice(i, i + 3).map((s) => rate(s) - mid)
    if (diff.every((v) => v > limit) || diff.every((v) => v < -limit)) start = i
  }
  return start ? Date.parse(x[start].starts) : 0
}

// Block bootstrap keeps observations from the same account and six-hour block together.
function interval(rows: Sample[], fit: (r: Sample[]) => number[] | null) {
  const groups = new Map<string, Sample[]>()
  for (const r of rows) {
    const k = r.account_id + '-' + Math.floor(Date.parse(r.ends) / (day / 4))
    if (!groups.has(k)) groups.set(k, [])
    groups.get(k)!.push(r)
  }
  const blocks = [...groups.values()]
  const draws: number[][] = []
  if (blocks.length < 5) return draws
  let seed = 71
  for (let i = 0; i < 120; i++) {
    const draw = fit(
      blocks.flatMap(
        () => blocks[(seed = (seed * 16807) % 2147483647) % blocks.length],
      ),
    )
    if (draw) draws.push(draw)
  }
  return draws
}
function band(draws: number[][], index: number) {
  if (draws.length < 96 || index < 0) return null
  const values = draws.map((d) => d[index] * price).sort((a, b) => a - b)
  return [
    values[Math.floor(values.length * 0.025)],
    values[Math.ceil(values.length * 0.975) - 1],
  ]
}
export function costRows(data: Inputs, ids: number[], days = 7) {
  const selected = (data.totals || []).filter((t) => ids.includes(t.account_id))
  const names = [...new Set(selected.map((t) => t.model))]
  const all = (data.samples || []).filter((s) => ids.includes(s.account_id))
  const now = Date.parse(data.now || '') || Date.now()
  const since = now - days * day
  const steps = all.filter((s) => s.kind === '1')
  const candidates = [...new Set(all.flatMap((s) => Object.keys(s.amounts)))]
  const cuts = new Map(candidates.map((m) => [m, changePoint(steps, m)]))
  const after = (s: Sample) =>
    Date.parse(s.starts) >= since &&
    Object.keys(s.amounts).every(
      (m) => Date.parse(s.starts) >= (cuts.get(m) || 0),
    )
  const windows = all.filter((s) => s.kind === '5' && after(s))
  const models = candidates.filter(
    (m) => windows.filter((s) => share(s, m) >= 0.05).length >= 3,
  )
  const clean = windows.filter(
    (s) => sum(models.map((m) => share(s, m))) >= 0.98,
  )
  const split = Math.floor(clean.length * 0.8),
    test = clean.slice(split)
  let train = clean.slice(0, split)
  const solve = (s: Sample[]) =>
    models.length && s.length >= 3 * models.length ? regress(s, models) : null
  const pilot = solve(train)
  const error = (s: Sample, b: number[]) =>
    Math.abs(sum(models.map((m, i) => (s.amounts[m] || 0) * b[i])) - s.pct) /
    s.pct
  if (pilot) train = stable(train, (s) => error(s, pilot))
  const beta = solve(train)
  const draws = beta ? interval(train, solve) : []
  const stats = models.map((m, i) => {
    const n = train.filter((s) => share(s, m) >= 0.05).length
    const check = test.filter((s) => share(s, m) >= 0.2)
    const err =
      beta && check.length
        ? sum(check.map((s) => error(s, beta))) / check.length
        : Infinity
    const range = band(draws, i)
    const confidence =
      n >= 30 &&
      check.length >= 6 &&
      err <= 0.05 &&
      range &&
      range[1] <= range[0] * 1.5
        ? 'high'
        : n >= 10 && check.length >= 2 && err <= 0.1
          ? 'medium'
          : 'low'
    return { n, confidence, range }
  })
  return names
    .map((m) => {
      const usage = selected.filter((t) => t.model === m)
      const total = (v: (t: Total) => number) => sum(usage.map(v))
      const billed = total((t) => t.billed),
        units = total((t) => t.units)
      const i = models.indexOf(m),
        stat = stats[i]
      const formal = beta && stat?.n >= 3 ? beta[i] : null
      const residuals: Sample[] = []
      for (const s of steps) {
        if (share(s, m) < 0.5 || !after(s)) continue
        let pct = s.pct
        for (const [other, amount] of Object.entries(s.amounts)) {
          if (other === m) continue
          const j = models.indexOf(other)
          if (!beta || !stats[j] || stats[j].confidence === 'low') {
            pct = 0
            break
          }
          pct -= beta[j] * amount
        }
        if (pct > 0) residuals.push({ ...s, pct })
      }
      const short = stable(residuals, (s) => s.pct / s.amounts[m])
      const estimate = (ss: Sample[]) => [
        sum(ss.map((s) => s.pct)) / sum(ss.map((s) => s.amounts[m])),
      ]
      const early = short.length >= 2 ? estimate(short)[0] : null
      const rate = formal || early
      const input =
        rate && units > 0 && !usage.some((t) => t.unpriced)
          ? rate * price
          : null
      const cost = input !== null ? input * units : null
      const weighted = (
        v: (t: Total) => number | null,
        w: (t: Total) => number,
      ) => {
        const valid = usage.filter((t) => v(t) != null)
        const den = sum(valid.map(w))
        return den ? sum(valid.map((t) => v(t)! * w(t))) / den : null
      }
      const component = (ratio: number | null) =>
        ratio !== null && input ? ratio * input : null
      const trend = [1, 7, 30].map((d) => {
        const group = stable(
          steps.filter(
            (s) => share(s, m) === 1 && Date.parse(s.starts) >= now - d * day,
          ),
          (s) => s.pct / s.amounts[m],
        )
        return group.length >= 2 ? estimate(group)[0] * price : null
      })
      return {
        model: m,
        billed,
        tokens: total((t) => t.tokens),
        cost,
        input,
        premium: cost ? 100 * (billed / cost - 1) : null,
        n: formal ? stat.n : short.length,
        confidence: !input
          ? 'insufficient'
          : formal
            ? stat.confidence
            : 'early',
        range: !input
          ? null
          : formal
            ? stat.range
            : band(interval(short, estimate), 0),
        cache: component(
          weighted(
            (t) => t.cache_ratio,
            (t) => t.reads,
          ),
        ),
        write: component(
          weighted(
            (t) => t.write_ratio,
            (t) => t.writes,
          ),
        ),
        output: component(
          weighted(
            (t) => t.output_ratio,
            (t) => t.outputs,
          ),
        ),
        cacheSale: weighted(
          (t) => t.cache_sale ?? null,
          (t) => t.reads,
        ),
        writeSale: weighted(
          (t) => t.write_sale ?? null,
          (t) => t.writes,
        ),
        outputSale: weighted(
          (t) => t.output_sale ?? null,
          (t) => t.outputs,
        ),
        sale: weighted(
          (t) => t.sale,
          (t) => t.inputs,
        ),
        trend,
        change: cuts.get(m),
        excluded: formal
          ? split - train.length
          : residuals.length - short.length,
      }
    })
    .sort((a, b) => b.billed - a.billed)
}
