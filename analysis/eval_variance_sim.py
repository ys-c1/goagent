"""Monte Carlo verification for the repeated-evaluation variance analysis.

Model: question q has a latent logit gap delta_q (model skill minus difficulty).
At temperature T the per-run correctness probability is p_q(T) = sigmoid(delta_q / T):
  T -> 0   : deterministic (argmax decoding), p in {0, 1}
  T -> inf : uniform sampling, p -> 1/2 (max entropy, max variance)

Manual-review baseline mu0: a human reviews ONE canonical (greedy, T->0) answer
per question and marks it right/wrong -> mu0 = P(delta > 0).

Four evaluation groups: n in {3, 10} repetitions x T in {0.2, 0.8}.
For each group we simulate R independent evaluation rounds. In each round every
question is run n times; the round's conclusion is the mean pass rate.
  fluctuation  = std(conclusion over R rounds) / mu0      (relative, vs manual review)
  proportion deviation = |mu(T) - mu0| / mu0              (systematic shift)
Flag: fluctuation > 10%.
"""

import numpy as np

rng = np.random.default_rng(42)

N_Q = 500          # questions in the benchmark
R = 4000           # repeated evaluation rounds per group
DELTA_MU, DELTA_SD = 0.6, 1.3

delta = rng.normal(DELTA_MU, DELTA_SD, N_Q)


def sigmoid(x):
    return 1.0 / (1.0 + np.exp(-x))


def p_of_T(T):
    return sigmoid(delta / T)


# ---- Part 1: single-run variance vs temperature ------------------------------
print("=== Part 1: single-run Bernoulli variance p(1-p) vs temperature ===")
print(f"{'T':>6} {'mean p':>8} {'mean var p(1-p)':>16} {'frac max-var (var/0.25)':>22}")
for T in (0.0, 0.2, 0.5, 0.8, 1.5):
    if T == 0.0:
        p = (delta > 0).astype(float)
    else:
        p = p_of_T(T)
    v = p * (1.0 - p)
    print(f"{T:>6.1f} {p.mean():>8.4f} {v.mean():>16.4f} {v.mean()/0.25:>22.3f}")

# ---- Manual-review baseline ---------------------------------------------------
mu0 = float((delta > 0).mean())
print(f"\nmanual-review baseline mu0 (greedy, human-verified) = {mu0:.4f}")

# ---- Part 2: variance of the n-run mean scales as 1/n ------------------------
print("\n=== Part 2: std of the n-run mean estimate vs n (T=0.8) ===")
p = p_of_T(0.8)
print(f"{'n':>5} {'empirical std':>14} {'theory sqrt(V/n)':>17} {'ratio emp/theory':>17}")
V = float((p * (1 - p)).mean())
for n in (1, 3, 10, 30, 100):
    est = rng.binomial(n, p, size=(R, N_Q)).mean(axis=1) / n
    emp = float(est.std())
    the = float(np.sqrt(V / n / N_Q))  # dataset-level: also averaged over N_Q questions
    print(f"{n:>5} {emp:>14.5f} {the:>17.5f} {emp/the:>17.3f}")

# ---- Part 4: four groups ------------------------------------------------------
# The scenario in the brief is per-question ("same question, 5 runs"), so the
# conclusion whose fluctuation matters is ONE question's estimated pass rate
# p_hat = k/n. fluctuation = mean over questions of std(p_hat), relative to mu0.
# The dataset-level accuracy (averaged over N_Q questions) is shown for context.
print("\n=== Part 4: four groups, conclusion fluctuation vs manual review ===")
print(f"{'n':>4} {'T':>4} {'mu(T)':>8} {'per-q fluct':>12} "
      f"{'dataset fluct':>14} {'prop. dev.':>11} {'flag(>10%)':>11}")
rows = []
for n in (3, 10):
    for T in (0.2, 0.8):
        p = p_of_T(T)
        muT = float(p.mean())
        # empirical per-question std of p_hat across R rounds
        phat = rng.binomial(n, p, size=(R, N_Q)) / n       # (R, N_Q)
        perq_std = float(phat.std(axis=0).mean())
        fluct = perq_std / mu0
        ds_std = float(phat.mean(axis=1).std())
        ds_fluct = ds_std / mu0
        dev = abs(muT - mu0) / mu0
        flag = "FLAG" if fluct > 0.10 else ""
        rows.append((n, T, muT, fluct, ds_fluct, dev, flag))
        print(f"{n:>4} {T:>4.1f} {muT:>8.4f} {fluct:>11.2%} "
              f"{ds_fluct:>13.2%} {dev:>10.2%} {flag:>11}")

# ---- Opening scenario: cherry-picking 2 good runs out of 5 --------------------
print("\n=== Cherry-pick check: true p=0.4, 5 runs, report only the wins ===")
k = rng.binomial(5, 0.4, size=100000)
print(f"P(exactly 2/5 correct)            = {(k == 2).mean():.4f}  (the reported run set)")
print(f"P(at least one 2/5 outcome in 5)  = 1")
print(f"E[runs correct]/5                 = {k.mean()/5:.4f}  (the honest estimate)")
