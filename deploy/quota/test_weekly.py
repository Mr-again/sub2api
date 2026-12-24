import json
import unittest

from weekly import (BASE, DAY, Rate, Request, Sample, Window, allocate, calibrate,
                    fit, lookup, segments, stable_fit, windows)
from weekly_job import aggregate, collect


def request(ts, user=1, tokens=1, model='astra'):
    return Request(ts, user, model, (tokens, 0, 0, 0))


def rate(value, start=0):
    return (start, Rate(start, start+DAY, [value, 0, 0, 0], [], 20, 5, 0., 2))


class WeeklyQuotaTest(unittest.TestCase):
    def test_conservation_shared_and_external(self):
        w = Window(1, 'plus', 0, 10, 5, [request(1, 1, 3), request(2, 2, 2)])
        rates = {('plus','astra'): [rate(1)], (BASE,'astra'): [rate(.05)]}
        a, b = list(allocate(w, rates))
        self.assertEqual([a[-2], b[-2]], [.03,.02])
        self.assertAlmostEqual(a[-1] + b[-1], .0025)
        self.assertEqual([r[-2] for r in allocate(w, {})], [.03, .02])
        w.delta = 15
        rows = list(allocate(w, rates))
        self.assertEqual(rows[-1][4:], ('unassigned', 0, .1, None))
        self.assertAlmostEqual(sum(r[-2] for r in rows), .15)
        self.assertEqual([r[4] for r in allocate(w, {})], ['pending','pending','unassigned'])

    def test_historical_ratios_and_reference_change(self):
        rates = {('plus','astra'): [rate(20),rate(16,2000)],
                 (BASE,'astra'): [rate(1),rate(2,3500)]}
        data = [Window(1, BASE, 0, 10, 40,[request(1,1,40)]),
                Window(2, 'plus', 0, 10, 200,[request(1,1,10)]),
                Window(2, 'plus', 2000, 2020, 160,[request(2010,1,10)])]
        rows = aggregate(data, {}, rates, 0, 3000)
        self.assertAlmostEqual(sum(r[11] for r in rows), .60)
        self.assertEqual([r[8] for r in rows], [0, 0, 2000])
        self.assertEqual([round(r[12], 2) for r in rows], [.40, 2., 1.6])
        self.assertEqual([r[13] for r in rows], [40, 10, 10])
        self.assertEqual(rows, aggregate(data, {}, rates, 0, 1800) +
                         aggregate(data, {}, rates, 1800, 3000))
        w = Window(2, 'plus', 3500, 4010, 16,[request(4000)])
        self.assertAlmostEqual(next(allocate(w, rates))[-1], .02)

    def test_no_rate_is_not_zero(self):
        w = Window(1, 'newplan', 0, 1, 5,[request(1)])
        self.assertEqual(next(allocate(w, {}))[-2:], (.05, None))
        w.delta = None
        self.assertEqual(next(allocate(w, {}))[-2:], (None, None))
        rates = {('newplan','astra'): [rate(5)]}
        self.assertEqual(next(allocate(w, rates))[4:], ('provisional',1,.05,None))
        rates[('newplan','astra')].append((5, None))
        self.assertIsNone(lookup(rates,'newplan',request(6))[1])

    def test_reset_tier_change_and_incomplete_edges(self):
        rows = [(0, BASE, None, 91, 'initial'),(1,BASE,None,92,None),
                (2,BASE,request(2),None,False),(3,BASE,None,94,None),
                (4,BASE,request(4),None,False),(5,BASE,None,0,'normal'),
                (6,BASE,None,1,None),(7,'plus',request(7),None,False),
                (8,'plus',None,40,None),(9,'plus',None,41,None),
                (10,'plus',request(10),None,False),(11,'plus',None,46,None),
                (12,'plus',None,46,None),(30000,'plus',None,60,None)]
        result = list(windows(1, rows))
        self.assertEqual([w.delta for w in result], [2,None,None,5])
        self.assertEqual([r.time for w in result for r in w.work], [2,4,7,10])

    def test_header_time_alignment_preserves_reporting_time(self):
        values = [[5, 0,1,BASE,100,[0,'initial'],0], [5,1,1,BASE,100,[1,None],1],
                  [5,31,0,BASE,100,[1,'astra',30,2,4,1],2], [5,2,1,BASE,100,[6,None],2]]
        data, inferred = collect(map(json.dumps, values))
        self.assertEqual(inferred, {5:100})
        self.assertEqual(data[0].work[0].time,31)
        self.assertEqual(data[0].delta,5)

    def test_learning_requires_account_support_and_validation(self):
        rows = [Sample(i%2,i,i+1,(1,0,0,0),5) for i in range(25)]
        self.assertIsNone(fit(rows[:-1]))
        self.assertIsNone(fit(rows[:1]*25))
        self.assertEqual(fit(rows).beta,[5,0,0,0])
        self.assertIsNone(fit(rows).predict((1,1,0,0)))
        self.assertIsNone(fit(rows[:20]+[Sample(1,i,i+1,(2,0,0,0),5) for i in range(5)]))

    def test_input_output_and_cache_weights(self):
        rows = []
        for i in range(100):
            x = [0.,0.,0.,0.]
            x[i%4] = 5 / [1.,4.,.1,2.][i%4]
            rows.append(Sample(i%2,i,i+1,tuple(x),5.))
        self.assertAlmostEqual(fit(rows).predict((1,1,1,1)),7.1)

    def test_multi_account_change_not_single_account_spike(self):
        before = [Sample(i%2,i,i+1,(1,0,0,0),5) for i in range(30)]
        after = [Sample(i%2,i,i+1,(.5,0,0,0),5) for i in range(30,60)]
        self.assertEqual([len(s) for s in segments(before+after)], [30,30])
        for s in after:
            s.account = 1
        self.assertEqual(len(list(segments(before+after))),1)
        ref = stable_fit(before+after)
        self.assertEqual(ref.isolated, {1:30})
        rates = {(BASE, 'astra'): [(0,ref)]}
        self.assertIsNone(lookup(rates,BASE,request(40),1)[1])
        self.assertEqual(lookup(rates,BASE,request(40),2)[1], 5)

    def test_learns_twenty_without_price_and_new_sku(self):
        data = []
        for i in range(30):
            for tier, work in [(BASE, 20), ('newsku',1)]:
                data.append(Window(i%2,tier,i*10,i*10+5,5,[request(i*10+1,1,work)]))
        rates = calibrate(data)
        self.assertEqual(next(allocate(data[-1], rates))[-1],.0025)
        self.assertIsNone(lookup(rates, BASE, request(DAY*3))[1])

    def test_mixed_single_owner_and_shared_edges(self):
        a, b = request(1), request(2, 1, 3, 'other')
        w = Window(1, BASE, 0, 3, 5, [a, b])
        rows = list(allocate(w, {}))
        self.assertEqual(rows[0][4], 'single_mixed')
        self.assertAlmostEqual(sum(r[-2] for r in rows), .05)
        w.work[1] = request(2, 2, 3, 'other')
        self.assertEqual(next(allocate(w, {}))[4], 'pending_shared')
        w.edges = ((1, 21, 1), (3, 25, 2))
        self.assertEqual([r[-2] for r in allocate(w, {})], [.01, .04])
        w.delta = None
        self.assertEqual(next(allocate(w, {}))[4], 'pending_edge')

    def test_small_proxy_is_bounded_and_never_used_for_conversion(self):
        rates = {('plus', 'astra'): [rate(1)], (BASE, 'astra'): [rate(.05)]}
        w = Window(1, 'plus', 0, 10, 5, [request(1, 1, 4.9), request(2, 2, .1, 'other')])
        a, b = allocate(w, rates)
        self.assertEqual(b[4], 'approximate')
        self.assertIsNone(b[-1])
        self.assertAlmostEqual(a[-2]+b[-2], .05)
        for other in [request(2, 2, .5, 'other'), request(2, 2, .1, 'other / long')]:
            w.work[1] = other
            self.assertIsNone(next(allocate(w, rates))[-2])

    def test_shape_transfer_checks_time_accounts_and_holdout(self):
        from weekly import scaled_fit
        rows = [Sample(i%2,i,i+1,(1,0,0,0),5) for i in range(25)]
        donor = rate(100, 3)[1]
        result = scaled_fit(rows, 'plus', donor)
        self.assertEqual(result.beta, [5,0,0,0])
        self.assertEqual(result.shape_from, 'plus')
        self.assertEqual(result.start, 3)
        self.assertIsNone(scaled_fit(rows[:24], 'plus', donor))
        self.assertIsNone(scaled_fit(rows, 'plus', result))
        self.assertIsNone(scaled_fit(rows, 'plus', rate(100,30)[1]))
        self.assertIsNone(scaled_fit([rows[0]]*25, 'plus', donor))
        rows[-1].x = (3,0,0,0)
        self.assertIsNone(scaled_fit(rows, 'plus', donor))
