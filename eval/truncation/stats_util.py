"""纯标准库统计检验，替代 scipy（使评测在 python -I 隔离模式下可运行）。

只实现本实验需要的两个精确检验：
- fisher_exact_2x2_sided：2x2 Fisher 精确检验双侧 p 值（超几何分布）；
- binom_test_two_sided：二项检验双侧 p 值（McNemar 用，p0=0.5）。
"""
from __future__ import annotations

from math import comb


def _hypergeom_prob(k: int, row1: int, col1: int, n: int) -> float:
    """P(X=k)，X 服从超几何分布（从 n 中抽 row1，其中 col1 个成功）。"""
    return comb(col1, k) * comb(n - col1, row1 - k) / comb(n, row1)


def fisher_exact_2x2_sided(table: list[list[int]]) -> tuple[float, float]:
    """返回 (odds_ratio, two_sided_p)。table=[[a,b],[c,d]]。"""
    (a, b), (c, d) = table
    n = a + b + c + d
    row1, col1 = a + b, a + c
    if row1 == 0 or col1 == 0 or n - row1 == 0 or n - col1 == 0:
        return float("nan"), 1.0
    odds = (a * d) / (b * c) if b * c else float("inf")
    k_lo = max(0, row1 + col1 - n)
    k_hi = min(row1, col1)
    p_obs = _hypergeom_prob(a, row1, col1, n)
    p_two = sum(_hypergeom_prob(k, row1, col1, n)
                for k in range(k_lo, k_hi + 1)
                if _hypergeom_prob(k, row1, col1, n) <= p_obs + 1e-15)
    return odds, min(1.0, p_two)


def binom_test_two_sided(k: int, n: int, p0: float = 0.5) -> float:
    """二项检验双侧 p：把概率不大于观测概率的取值全部累加。"""
    if n == 0:
        return 1.0
    k = max(0, min(k, n))

    def prob(x: int) -> float:
        return comb(n, x) * (p0 ** x) * ((1 - p0) ** (n - x))

    p_obs = prob(k)
    return min(1.0, sum(prob(x) for x in range(n + 1) if prob(x) <= p_obs + 1e-15))
