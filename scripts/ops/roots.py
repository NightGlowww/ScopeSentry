"""可注册域归并：把「主机名」和「房源」分开。

为什么需要（2026-12-02 实测）：subdomain.rootDomain 字段里混着 3 段主机名 ——
`qaa.priceline.com`、`qab.priceline.com` 各算一个「根域」，于是「库内还有多少根域没扫」
被算成 7331，而真实的可注册域只有 1149 个待扫。差了 6 倍，结论会从「要扫 17 天」变成「2.7 天」。

口径：取最后两段；命中多段公共后缀（com.cn / co.uk …）取三段。
这里刻意不引入 PSL 依赖：Go 侧 internal/utils/helper.GetRootDomain 用的是 x/net/publicsuffix，
而这两个 ops 脚本跑在宿主机上，装不了 Python 的 PSL 包。代价是冷门后缀可能归并错，
所以对外报数时一律写「近似」。
"""

MULTI_SUFFIX = {
    "com.cn", "net.cn", "org.cn", "gov.cn", "edu.cn", "ac.cn",
    "co.uk", "org.uk", "ac.uk", "gov.uk",
    "com.au", "net.au", "co.jp", "or.jp", "ne.jp",
    "co.kr", "or.kr", "com.tw", "com.hk", "com.sg", "com.br",
    "com.mx", "co.in", "co.nz", "com.tr", "com.ru", "co.za",
    "com.ar", "com.pl", "co.id",
}


# 二段公共后缀的「首段」惯用词：`com.do` / `co.cr` / `org.gt` 这类整行其实是后缀本身，
# 不是房源。roots.txt 里混进了一批这样的行（2026-12-02 实测 co.cr/com.do/com.ec/com.gt…），
# 它们过不了 DNS 检查，但白白占掉每轮的候选数与一次 DNS 查询。
_SUFFIX_LEAD = {
    "com", "net", "org", "co", "gov", "edu", "ac", "or", "ne", "go", "mil", "nic",
}


def looks_like_suffix(host: str) -> bool:
    """整行只是公共后缀本身（com.do / co.cr），不是可测绘的根域。"""
    parts = host.strip().strip(".").lower().split(".")
    if len(parts) != 2:
        return False
    return parts[0] in _SUFFIX_LEAD


def registrable(host: str) -> str:
    """把主机名归并成可注册域（近似）。空值返回空串。"""
    if not host:
        return ""
    h = host.strip().strip(".").lower()
    if not h:
        return ""
    parts = h.split(".")
    if len(parts) <= 2:
        return h
    if ".".join(parts[-2:]) in MULTI_SUFFIX:
        return ".".join(parts[-3:])
    return ".".join(parts[-2:])
