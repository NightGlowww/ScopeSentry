#!/usr/bin/env python3
"""mapping_feeder 的纯函数回归：泛解析判据是最容易改错的地方（改错就会把真根域挡掉）。

跑法：python3 scripts/ops/test_mapping_feeder.py
"""
import os
import sys
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import mapping_feeder as f  # noqa: E402


class TestWildcardByData(unittest.TestCase):
    """判据来自 2026-11-29 生产实测的七个根域。"""

    def test_known_wildcards_are_flagged(self):
        cases = {
            "getdelta.io": (47156, 596),      # 79 条/IP
            "lansweeper.com": (7113, 74),     # 96 条/IP
            "felixforus.ca": (13654, 2),      # 6827 条/IP
            "swapcard.com": (12186, 8),       # 1524 条/IP
            "coinmarketcap.com": (21032, 592),  # 35.5 条/IP
        }
        for root, (n, ips) in cases.items():
            self.assertTrue(f.wildcard_by_data(n, ips), root)

    def test_legit_big_roots_are_not_flagged(self):
        cases = {
            "telenor.se": (1153, 400),     # 2.9 条/IP
            "nubank.com.br": (366, 157),   # 2.3 条/IP
        }
        for root, (n, ips) in cases.items():
            self.assertFalse(f.wildcard_by_data(n, ips), root)

    def test_small_roots_never_flagged(self):
        self.assertFalse(f.wildcard_by_data(99, 1))
        self.assertFalse(f.wildcard_by_data(0, 0))
        self.assertFalse(f.wildcard_by_data(500, 0))  # 没有 IP 数据就不下结论

    def test_boundaries(self):
        # 极少数 IP + 每条 IP 摊到 >=50 个子域
        self.assertTrue(f.wildcard_by_data(100, 2))
        self.assertFalse(f.wildcard_by_data(99, 2))
        # 密度判据要同时满足条数与密度
        self.assertTrue(f.wildcard_by_data(5000, 250))
        self.assertFalse(f.wildcard_by_data(4999, 249))
        self.assertFalse(f.wildcard_by_data(5000, 251))


class TestParseOfMongoOutput(unittest.TestCase):
    """mongo --eval 会把脚本本身回显到 stdout，解析必须按形状过滤。"""

    def test_read_roots_file_skips_noise(self):
        import tempfile
        with tempfile.NamedTemporaryFile("w", suffix=".txt", delete=False) as fh:
            fh.write("Example.COM\n\n# comment\nco.il\nwww.foo.com\nbar.io\n")
            path = fh.name
        try:
            got = f.read_roots_file(path)
        finally:
            os.unlink(path)
        self.assertEqual(got, ["example.com", "bar.io"])


if __name__ == "__main__":
    unittest.main(verbosity=2)