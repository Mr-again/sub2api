"""Attribute non-overlapping weekly-counter changes. All internal rates are
percentage points per million tokens. No currency or account price is used.
"""
from collections import defaultdict
from dataclasses import dataclass, field
from statistics import median

from analyze import nnls

DAY = 86400
BASE = 'pro'
UNKNOWN = {'unknown', 'abnormal'}


@dataclass(frozen=True)
class Request:
    time: float
    user: int
    model: str
    tokens: tuple  # uncached input, output, cache read, cache write (millions)


@dataclass
class Window:
    account: int
    tier: str
    start: float
    end: float
    delta: float  # None for an incomplete observation
    work: list
    edges: tuple = ()


def windows(account, events):
    """Input ordered by observation time, requests first on ties.
    Wait for a counter edge after reset. Do not charge the first partial
    increment to the request that happened to cross an integer boundary.
    """
    previous = None
    tier = None
    work = []
    base = start = None
    edge = None
    last = None
    edges = []

    def flush():
        if edge:
            ts, pct, n = edge
            yield Window(account, tier, start, ts, pct - base, work[:n], tuple(edges))
        else:
            n = 0
        if work[n:]:
            yield Window(account, tier, work[n].time, last, None, work[n:])

    for ts, plan, request, pct, reset in events:
        if tier != plan or reset or (previous is not None and ts - previous > 6 * 3600):
            yield from flush()
            work, edge, base, previous, start = [], None, None, None, None
            edges = []
            tier = plan
        last = ts
        if request:
            work.append(request)
            continue
        if previous is not None and pct > previous_pct:
            if base is None:
                if work:
                    yield Window(account, tier, previous, ts, None, work)
                work, start, base = [], ts, pct
            else:
                edge = (ts, pct, len(work))
                edges.append(edge)
                if pct - base >= 5:
                    yield Window(account, tier, start, ts, pct - base, work, tuple(edges))
                    edges = []
                    work, edge, start, base = [], None, ts, pct
        previous, previous_pct = ts, pct
    yield from flush()


@dataclass
class Sample:
    account: int
    start: float
    end: float
    x: tuple
    y: float


def samples(windows):
    # Mixed-model windows are useful for allocation, not for identification.
    groups = defaultdict(list)
    for w in windows:
        if (w.tier in UNKNOWN or not w.delta or not 5 <= w.delta <= 8
                or w.end - w.start > DAY or not w.work
                or len({r.model for r in w.work}) != 1):
            continue
        x = tuple(map(sum, zip(*(r.tokens for r in w.work))))
        if sum(x) > 0:
            groups[w.tier, w.work[0].model].append(Sample(w.account, w.start, w.end, x, w.delta))
    return groups


def dot(x, y):
    return sum(a * b for a, b in zip(x, y))


@dataclass
class Rate:
    start: float
    end: float
    beta: list
    mix: list
    train: int
    validation: int
    error: float
    accounts: int
    isolated: dict = field(default_factory=dict)

    shape_from: str = ""

    def predict(self, x):
        if not sum(x) or any(a and not b for a, b in zip(x, self.beta)):
            return None
        if self.mix:
            # A scalar rate is identifiable only for comparable token mixtures.
            if any(abs(a / sum(x) - b) > max(.002, .25 * b) for a, b in zip(x, self.mix)):
                return None
        return dot(self.beta, x)


def fit(rows):
    """Time holdout plus independent-account check. Never infer a tier-wide
    conversion from a single account or an ill-conditioned feature matrix.
    """
    n = len(rows) * 4 // 5
    train, test = rows[:n], rows[n:]
    accounts = {r.account for r in train}
    if n < 20 or len(test) < 5 or len(accounts) < 2:
        return None
    active = [i for i in range(4) if any(r.x[i] for r in train)]
    scale = [max(r.x[i] for r in train) for i in range(4)]
    matrix = [({i: r.x[i] / scale[i] for i in active}, r.y) for r in train]
    b = nnls(matrix, active)
    mix = []
    if b and min(b) > 0:
        beta = [0.] * 4
        for i, value in zip(active, b):
            beta[i] = value / scale[i]
    else:
        mix = [median(r.x[i] / sum(r.x) for r in train) for i in range(4)]
        beta = [median(r.y / sum(r.x) for r in train)] * 4
    result = Rate(rows[0].start, rows[-1].end, beta, mix, n, len(test), 0, len(accounts))
    ratios = defaultdict(list)
    for r in train:
        p = result.predict(r.x)
        if p:
            ratios[r.account].append(r.y / p)
    # Reject a model whose result is not reproducible on another account.
    if sum(len(v) >= 3 and abs(median(v) - 1) <= .15 for v in ratios.values()) < 2:
        return None
    result.error = sum(abs((result.predict(r.x) or 0) - r.y) for r in test) / sum(r.y for r in test)
    return result if result.error <= .15 else None


def segments(rows):
    """A fleet change needs a sustained shift on multiple accounts and
    improvement on subsequent observations. An isolated spike does not cut history.
    """
    rows = sorted(rows, key=lambda r: r.end)
    start = 0
    base = None
    for i, r in enumerate(rows):
        if i and (r.start - rows[i-1].end > 3 * DAY or r.end - rows[start].start > 14 * DAY):
            yield rows[start:i]
            start, base = i, None
        if i - start < 25 or i + 5 >= len(rows):
            continue
        if not base and (i - start - 25) % 5 == 0:
            base = fit(rows[max(i-60, start):i])
        if not base:
            continue
        check = rows[i:i+6]
        if len({v.account for v in check[:4]}) < 2:
            continue
        ratios = [v.y / (base.predict(v.x) or float('inf')) for v in check]
        if min(ratios) <= 0 or not (min(ratios[:4]) > 1.3 or max(ratios[:4]) < .7):
            continue
        factor = median(ratios[:4])
        if all(abs(t / factor - 1) < .15 and abs(t / factor - 1) < abs(t - 1) for t in ratios[4:]):
            yield rows[start:i]
            start, base = i, None
    if rows[start:]:
        yield rows[start:]


def stable_fit(rows):
    """Quarantine a single account after repeated deviations from an
    already validated reference. Fleet-wide changes have been split first.
    """
    baseline = fit(rows[:25])
    if not baseline or len(rows) < 28:
        return fit(rows)
    isolated = {}
    streak = defaultdict(list)
    for row in rows[25:]:
        prediction = baseline.predict(row.x)
        run = streak[row.account]
        if not prediction or abs(row.y / prediction - 1) <= .3:
            run.clear()
            continue
        run.append(row.start)
        if len(run) == 3:
            isolated.setdefault(row.account, run[0])
    if len(isolated) != 1:
        return fit(rows)
    result = fit([r for r in rows if r.account not in isolated or r.start < isolated[r.account]])
    if result:
        result.isolated = isolated
    return result


def scaled_fit(rows, source, donor):
    """Borrow only relative token weights. Estimate scale on this tier's
    training windows with equal votes per account, then test in time order.
    """
    n = len(rows) * 4 // 5
    if n < 20 or donor.mix or donor.shape_from or donor.start >= rows[n].end or donor.end < rows[n].start:
        return None
    ratios = defaultdict(list)
    for r in rows[:n]:
        p = donor.predict(r.x)
        if not p:
            return None
        ratios[r.account].append(r.y / p)
    votes = [median(v) for v in ratios.values() if len(v) >= 3]
    if len(votes) < 2:
        return None
    scale = median(votes)
    if sum(abs(v / scale - 1) <= .15 for v in votes) < 2:
        return None
    result = Rate(max(donor.start, min(r.start for r in rows)), min(donor.end, rows[-1].end),
                  [b * scale for b in donor.beta], [], n, len(rows)-n, 0,
                  len(ratios), shape_from=source)
    # Never hide a bad held-out account by excluding it from the score.
    test = rows[n:]
    result.error = sum(abs((result.predict(r.x) or 0) - r.y) for r in test) / sum(r.y for r in test)
    if result.error > .15:
        return None
    streaks = defaultdict(list)
    for r in rows:
        prediction = result.predict(r.x)
        streak = streaks[r.account]
        if not prediction or abs(r.y / prediction - 1) <= .3:
            streak.clear()
            continue
        streak.append(r.start)
        if len(streak) == 3:
            result.isolated.setdefault(r.account, streak[0])
    return result if len(result.isolated) <= 1 else None


def calibrate(windows):
    rates = {}
    missing = []
    for key, rows in samples(windows).items():
        periods = []
        for group in segments(rows):
            start = min(r.start for r in group)
            rate = stable_fit(group)
            if rate:
                rate.start = start
            else:
                missing.append((key, group, periods, len(periods)))
            periods.append((start, rate))
        rates[key] = periods
    # A donor must be an independent direct fit for the identical model and
    # service variant. Pick by training support, never by target test error.
    for (tier, model), group, periods, i in missing:
        donors = [(rate.train, plan, rate) for (plan, name), history in rates.items()
                  if name == model and plan != tier for _, rate in history
                  if rate and not rate.mix and not rate.shape_from
                  and rate.start < group[-1].end and rate.end >= periods[i][0]]
        if donors:
            _, source, donor = max(donors, key=lambda item: item[:2])
            rate = scaled_fit(group, source, donor)
            if rate:
                # Never borrow a shape across a source segment boundary.
                if any(donor.start < cut <= group[-1].end for cut, _ in rates[source, model]):
                    continue
                periods[i] = (periods[i][0], rate)
    return rates


def rate_at(rates, tier, req, account=None):
    periods = rates.get((tier, req.model), [])
    for start, rate in reversed(periods):
        if req.time >= start:
            if rate and account in rate.isolated and req.time >= rate.isolated[account]:
                return start, None
            if rate and rate.start <= req.time <= rate.end + DAY:
                return max(start, rate.start), rate
            return start, None
    return None, None


def lookup(rates, tier, req, account=None):
    start, rate = rate_at(rates, tier, req, account)
    return start, rate.predict(req.tokens) if rate else None


def mixed_weights(w, rates, predictions):
    """Bound the influence of uncalibrated models in a closed window.
    Proxy weights are for sharing only, never a prediction or conversion.
    """
    if not all(sum(r.tokens) for r in w.work):
        return None
    models = {r.model for r, p in zip(w.work, predictions) if p}
    if len(models) != 1:
        return None
    model = next(iter(models))
    weights = []
    unknown = 0
    for r, p in zip(w.work, predictions):
        if not p:
            if (w.tier, r.model) in rates or ' / ' in r.model or ' / ' in model:
                return None
            proxy = Request(r.time, r.user, model, r.tokens)
            _, p = lookup(rates, w.tier, proxy, w.account)
            if not p:
                return None
            unknown += p
        weights.append(p)
    return weights if unknown <= .05 * sum(weights) else None


def allocate(w, rates):
    """Yield (timestamp,user,model,segment,basis,requests,native,equivalent).
    Only closed observed windows participate in the conservation invariant.
    """
    weights = [lookup(rates, w.tier, r, w.account) for r in w.work]
    predictions = [p for _, p in weights]
    multiple = len({r.user for r in w.work}) > 1
    available = w.delta
    basis = 'shared' if multiple else 'observed'
    if w.delta is None:
        basis = 'provisional'
    elif w.work:
        mixed = len({r.model for r in w.work}) > 1
        proxy = None
        if mixed and not all(predictions) and w.delta <= 8:
            proxy = mixed_weights(w, rates, predictions)
        if all(predictions) or proxy:
            if proxy:
                predictions = proxy
                basis = 'approximate' if multiple else 'single_mixed'
            expected = sum(predictions)
            if w.delta > expected * 1.3 + 1:
                available = expected
        elif w.delta > 8:
            available = 0
        else:
            # A single owner needs no model rate for the window total.
            # Time/model breakdown within the window remains approximate.
            predictions = [sum(r.tokens) for r in w.work]
            if multiple:
                profiles = {tuple(round(x / total, 6) for x in r.tokens)
                            for r, total in zip(w.work, predictions) if total}
                if mixed or len(profiles) != 1:
                    available = 0
            elif mixed:
                basis = 'single_mixed'
    # When no credible shared weights exist, recover single-owner intervals
    # between consecutive counter edges without subdividing calibration data.
    if available == 0 and multiple and len(w.edges) > 1 and w.delta <= 8:
        start, pct, pos = w.start, w.edges[-1][1] - w.delta, 0
        for end, value, n in w.edges:
            part = Window(w.account, w.tier, start, end, value-pct, w.work[pos:n])
            yield from allocate(part, rates)
            start, pct, pos = end, value, n
        return
    denom = sum(p or 0 for p in predictions)
    assigned = 0.
    pending = 'pending_edge' if w.delta is None else 'pending_shared' if multiple and w.delta <= 8 else 'pending'
    for r, (start, pred), weight in zip(w.work, weights, predictions):
        if w.delta is None:
            pct = pred
        else:
            pct = available * weight / denom if available and weight and denom else None
        raw = pct / 100 if pct is not None else None
        assigned += pct or 0
        equivalent = None
        if w.tier == BASE:
            equivalent = raw
        elif pred and raw is not None:
            ref_start, ref = lookup(rates, BASE, r)
            if ref:
                equivalent = raw * ref / pred
                start = max(start, ref_start)
        yield r.time, r.user, r.model, start, basis if raw is not None else pending, 1, raw, equivalent
    if w.delta and w.delta - assigned > 1e-8:
        yield w.end, None, '', None, 'unassigned', 0, (w.delta-assigned)/100, None
