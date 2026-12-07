# Independent auditor: reconstruct summary numbers from per_question.json
import json, sys, collections
p=sys.argv[1]
rows=json.load(open(p+'/per_question.json'))
summ=json.load(open(p+'/summary.json'))
cfg=summ['config']
by=collections.defaultdict(lambda: dict(q=0,ret=0,oor=0,hit=0,empty=0,kinds=collections.defaultdict(lambda: [0,0,0,0])))
for r in rows:
    m=by[r['pipeline']]
    m['q']+=1; m['ret']+=r['returned']; m['oor']+=r['out_of_range']; m['hit']+=1 if r['hit'] else 0
    if r['returned']==0: m['empty']+=1
    k=m['kinds'][r['kind']]
    k[0]+=1; k[1]+=r['returned']; k[2]+=r['out_of_range']; k[3]+=1 if r['hit'] else 0
for name,m in sorted(by.items()):
    acc=m['hit']/m['q']*100; prec=(m['ret']-m['oor'])/m['ret']*100 if m['ret'] else 0
    print(f"{name:22s} n={m['q']} acc={acc:.2f}% prec={prec:.2f}% overflow={m['oor']}/{m['ret']} empty={m['empty']}")
bad=[]
for s in summ['metrics']:
    nm=s['Name']+(f"-pool{cfg['PostPool']}" if s['Name']=='post-filter' else '')
    m=by.get(nm)
    if m is None:
        continue
    exp_acc=m['hit']/m['q']*100
    if abs(s['Acc']*100-exp_acc)>1e-9 or abs(s['Precision']*100-((m['ret']-m['oor'])/m['ret']*100))>1e-9:
        bad.append(nm)
print("reconcile:", "OK" if not bad else bad)
