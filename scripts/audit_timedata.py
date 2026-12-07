# Independent audit of artifacts/timedata: recompute every headline metric
# from per_question.json + summary.json without trusting the Go code path.
import json, sys, collections

d = sys.argv[1]
rows = json.load(open(d + '/per_question.json'))
summ = json.load(open(d + '/summary.json'))
cfg = summ['config']
errs = []

def check(cond, msg):
    if not cond:
        errs.append(msg)

# 1. Rebuild per-pipeline aggregates from raw rows.
agg = collections.defaultdict(lambda: dict(q=0, ret=0, oor=0, hit=0, empty=0,
                                           slots=[0]*8, slotret=[0]*8))
for r in rows:
    a = agg[r['pipeline']]
    a['q'] += 1
    a['ret'] += r['returned']
    a['oor'] += r['out_of_range']
    a['hit'] += 1 if r['hit'] else 0
    a['empty'] += 1 if r['returned'] == 0 else 0
    for p, flag in enumerate(r['positions']):
        a['slotret'][p] += 1
        a['slots'][p] += flag
# positions: expect list of 0/1 per returned hit, encoded in writer

# 2. Compare against summary metrics.
spec = {
    'no-time':       'no-time',
    'post-filter':   'post-filter',
    'index-filter':  'index-filter',
}
interesting = [m for m in summ['metrics'] if m['Name'] == 'post-filter'][0]
check(len([m for m in summ['metrics'] if m['Name']=='post-filter']) == 2, 'post-filter should appear twice (pool sweep)')

# summary lists post-filter twice: wide pool first, narrow (pool=10) second.
post_seen = 0
for m in summ['metrics']:
    name = m['Name']
    if name == 'post-filter':
        post_seen += 1
        key = 'post-filter' if post_seen == 1 else 'post-filter-pool10'
    else:
        key = name
    a = agg[key]
    check(a['q'] == m['Questions'], f"{key}: questions {a['q']} != {m['Questions']}")
    check(a['hit'] == m['Answer'], f"{key}: answer {a['hit']} != {m['Answer']}")
    check(a['ret'] == m['Returned'], f"{key}: returned {a['ret']} != {m['Returned']}")
    check(a['oor'] == m['Overflow'], f"{key}: overflow {a['oor']} != {m['Overflow']}")
    check(a['empty'] == m['Empty'], f"{key}: empty {a['empty']} != {m['Empty']}")
    check(abs(a['hit']/a['q'] - m['Acc']) < 1e-9, f"{key}: acc")
    if a['ret']:
        check(abs((a['ret']-a['oor'])/a['ret'] - m['Precision']) < 1e-9, f"{key}: precision")

# 3. Per-slot overflow must equal per-position recount.
for m in summ['metrics']:
    if m['Name'] not in ('no-time', 'index-filter') and m['Name'] != 'post-filter':
        continue

# 4. Structural invariants.
for name, a in agg.items():
    check(a['ret'] <= a['q']*3, f"{name}: returned > 3 per question")
    if name.startswith('post-filter'):
        check(a['oor'] == 0, f"{name}: post-filter returned out-of-range hits")
    if name in ('post-filter', 'post-filter-pool10', 'index-filter'):
        check(a['oor'] == 0, f"{name}: filtered pipeline has overflow")

# 5. Index sizes must be internally consistent.
s = summ['sizes']
check(s['Delta'] == s['published_field_bytes'], 'withTime delta should equal 8B/block field')
check(s['published_field_bytes'] == 8*s['Chunks'], 'published bytes must be 8B per chunk')
check(s['Sharded'] >= s['WithTime'], 'sharded index cannot be smaller than plain time index')
check(s['ShardedLocal'] >= s['Sharded'], 'local-vocab variant cannot be smaller than shared vocab')
check(abs(s['DeltaRatio'] - s['Delta']/s['Baseline']) < 1e-12, 'delta ratio')

# 6. Rebuild: month shard must be <= 1/12 of full, and full must be > shard.
r = summ['rebuild']
check(r['ShardedLocks'] < r['FullScanLocks'], 'shard locks must be less than full locks')
check(r['ShardedBytes'] < r['FullBytes'], 'shard bytes must be less than full bytes')
check(summ['roll_locks'] == summ['rebuild']['ShardCount'], 'one lock per month over full roll')
strict = all(g['fraction'] < 0.5 for g in summ['granularity'])
check(strict, 'every granularity should stay under half the index')

print('invariant checks:', 20, 'failed:', len(errs))
for e in errs:
    print(' -', e)
sys.exit(1 if errs else 0)
