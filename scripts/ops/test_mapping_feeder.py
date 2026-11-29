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


class TestLowYield(unittest.TestCase):
    """低产记忆的判据：只认「零资产 + 几乎零子域」这种极端形状。

    实测（2026-11-30，近 43 个 map-auto 任务）：6 个任务 stats.asset=0，
    其中 5 个连子域都只有 1~4 条 —— 这些根域挪走了一个并发槽位却几乎没有产出。
    判据放得太宽会误伤真房源（比如只有子域、没有 HTTP 的根域仍有价值），所以卡在 asset<=0 且 sub<=2。
    """

    def test_zero_asset_and_tiny_subdomain_is_low(self):
        # 任务零产出 + 根域在库里也几乎没有库存 → 才算低产
        self.assertTrue(f.is_low_yield(0, 1, 0))
        self.assertTrue(f.is_low_yield(0, 2, 5))
        self.assertTrue(f.is_low_yield(0, 0, 3))

    def test_real_root_with_existing_inventory_is_not_low(self):
        # 线上实测（2026-11-30）：atlassian.com 那次任务 stats=asset0/sub1，
        # 但库里这个根域有 64 条子域、107 个资产 —— 数据是别的任务发现的，这次只是没新增。
        # 把「本次任务没产出」当成「根域没价值」会直接砍掉房源。
        self.assertFalse(f.is_low_yield(0, 1, 64))
        self.assertFalse(f.is_low_yield(0, 2, 300))
        self.assertFalse(f.is_low_yield(0, 0, 6))

    def test_subdomains_alone_are_worth_keeping(self):
        # 本次就扫出几十条子域说明根域是活的，仍然值得再来一次（仓里有过 48 条子域 0 资产的样本）
        self.assertFalse(f.is_low_yield(0, 3, 0))
        self.assertFalse(f.is_low_yield(0, 48, 0))

    def test_any_asset_keeps_it(self):
        self.assertFalse(f.is_low_yield(1, 0, 0))
        self.assertFalse(f.is_low_yield(794, 580, 0))

    def test_bad_input_never_marks_low(self):
        # 统计字段缺失/类型异常时按「不知道」处理：误拉黑一个真根域比多跑一次贵得多
        self.assertFalse(f.is_low_yield("n/a", "?", 0))
        self.assertFalse(f.is_low_yield(None, None, 0))
        self.assertFalse(f.is_low_yield(None, 0, 0))   # stats 没冻结 ≠ 零产出
        self.assertFalse(f.is_low_yield(0, None, 0))
        self.assertFalse(f.is_low_yield(0, 0, None))   # 库存未知也不下结论


if __name__ == "__main__":
    unittest.main(verbosity=2)