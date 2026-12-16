import unittest
from analyze import windows, fit


class TestQuota(unittest.TestCase):
    def test_reset(self):
        rows=list(windows([(0,60,'initial',{}),(10,61,None,{'a':1}),
                           (20,1,'early',{'a':999}),(25,2,None,{'a':5}),(30,7,None,{'b':4})]))
        self.assertEqual([r for r in rows if r[0]=='5'],[('5',25,30,5,{'b':4})])

    def test_mixed(self):
        rows=[({'a':i,'b':100-2*i},5) for i in range(1,50)]
        a,b=fit(rows)
        self.assertAlmostEqual(a[2],.1,6)
        self.assertAlmostEqual(b[2],.05,6)
        self.assertLess(a[-1],.0001)

    def test_unidentifiable(self):
        self.assertFalse(fit([({'a':50,'b':50},5)]*100))
        self.assertFalse(fit([({'a':50},5)]*4))

    def test_partial_first_and_gap(self):
        points = [(0,32,'initial',{}),(1,33,None,{'a':1}),(2,34,None,{'a':3}),
                  (30000,35,None,{'a':7}),(30001,36,None,{'a':4}),(30002,37,None,{'a':5})]
        self.assertEqual([w[4]['a'] for w in windows(points)], [3,5])
