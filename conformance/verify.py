#!/usr/bin/env python3
"""観測（CLI と MCP）を事例と突き合わせ、「同じことができ、それを試験している」を確かめる。

  verify.py <観測.json>...            観測ごとに、全事例が期待どおりか
  verify.py --report <out.md> <CLI の観測> <MCP の観測>...   上に加えて、全体の証明の段取りと対応表

確かめること（どれか1つでも欠ければ失敗）
  A 母集合: CLI の全コマンド・全フラグが、要件か「対象外（理由つき）」のどちらか1つに分類されている
  B 網羅  : 要件が「全操作」「全引数」と言うとき、その1つ1つに事例がある。事例の無い要件が無い
  C 実施  : 観測が同じ事例の表（SHA-256）のもので、全事例が1回ずつある（飛ばしたものが無い）
  D 合致  : 観測 = 期待。CLI も MCP も同じ期待に等しいので、両者は等しい
"""
import hashlib, json, os, sys
HERE = os.path.dirname(os.path.abspath(__file__))
REQ = json.load(open(f'{HERE}/requirements.json')); RAW = open(f'{HERE}/cases.json', 'rb').read(); CASES = json.loads(RAW); OPS = json.loads(open(f'{HERE}/operations.json').read())
DIGEST = hashlib.sha256(RAW).hexdigest()

def canon(v):
    """JSON として同じなら同じとみなす（キーの順・空白・\\u の書き方の違いは意味を変えない）"""
    if isinstance(v, str) and v[:1] in '{[':
        try: return json.dumps(json.loads(v), sort_keys=True, ensure_ascii=False)
        except ValueError: pass
    return v
def creq(r):
    out = {'method': r['method'], 'path': r['path'], 'params': {k: [canon(x) for x in v] for k, v in sorted((r.get('params') or {}).items())}}
    if r['path'].startswith('/publish/') and 'ids' in out['params']: out['params']['ids'] = [','.join(sorted(x.split(','))) for x in out['params']['ids']]    # 集合
    if r.get('file'): out['file'] = {k: r['file'][k] for k in ('name', 'sha256')}
    if r.get('note'): out['note'] = r['note']
    return out
def value(s):
    try: return json.loads(s)
    except (ValueError, TypeError): return ('文字列', s)

def judge(c, o):
    """期待との違いを文の列で返す。空なら合致"""
    w, bad = c['want'], []
    got, want = [creq(r) for r in o['requests']], [creq(r) for r in w['requests']]
    skip = [creq(r) for r in w.get('mayskip') or []]
    if got != want and not (skip and got == [r for r in want if r not in skip]): bad.append(f'届いた要求が違う\n    期待 {json.dumps(want, ensure_ascii=False)[:900]}\n    観測 {json.dumps(got, ensure_ascii=False)[:900]}')
    if o['outcome'] != w['outcome']: bad.append(f'結末が違う: 期待 {w["outcome"]} / 観測 {o["outcome"]}（{(o.get("message") or "")[:200]}）')
    t, msg = o.get('text') or '', o.get('message') or ''
    if 'value' in w and value(t) != w['value']: bad.append(f'値が違う: 期待 {json.dumps(w["value"], ensure_ascii=False)[:300]} / 観測 {t[:300]}')
    if 'text' in w and t != w['text']: bad.append(f'文字列が違う: 期待 {w["text"]!r} / 観測 {t[:200]!r}')
    if 'message' in w and w['message'] not in msg: bad.append(f'理由が伝わらない: {w["message"]!r} が {msg[:200]!r} に無い')
    if 'status' in w and str(w['status']) not in msg: bad.append(f'状態の番号が伝わらない: {w["status"]} が {msg[:200]!r} に無い')
    for m in w.get('mentions') or []:
        if m not in t: bad.append(f'{m!r} が示されない: {t[:200]!r}')
    if 'warnings' in w:
        ws = o.get('warnings') or []
        if len(ws) != len(w['warnings']) or any(k not in x for k, x in zip(w['warnings'], ws)): bad.append(f'警告が違う: 期待 {w["warnings"]} / 観測 {ws}')
    if 'lines' in w:
        have = {l.lstrip('#').strip() for l in t.split('\n')}
        miss = [l for l in w['lines'] if l.lstrip('#').strip() not in have]
        if miss: bad.append(f'手引きに無い行が {len(miss)}: {miss[0][:120]}')
    if 'query' in w and o.get('query') != w['query']: bad.append(f'URL が違う: 期待 {w["query"]} / 観測 {o.get("query")}')
    if 'savedSha256' in w and o.get('savedSha256') != w['savedSha256']: bad.append('保存したバイト列が違う')
    return bad

def check(path):
    d = json.load(open(path)); bad = []; label = d['implementation']
    if d['cases'] != DIGEST: bad.append(f'別の事例の表の観測です（{d["cases"][:12]} ≠ {DIGEST[:12]}）')
    ids = [o['id'] for o in d['observed']]
    allowed = {c['id'] for c in CASES} - set(d.get('notApplicable') or {})
    for x in sorted(allowed - set(ids)): bad.append(f'{x}: 実施していない')
    if len(ids) != len(set(ids)) or set(ids) - allowed: bad.append('事例が重複しているか、表に無い')
    obs = {o['id']: o for o in d['observed']}; n = 0
    for c in CASES:
        if c['id'] in obs:
            b = judge(c, obs[c['id']]); n += not b; bad += [f'{c["id"]}: {x}' for x in b]
    print(f'{label}: {n} / {len(CASES)} 合致' + (f'（対象外 {len(d["notApplicable"])}）' if d.get('notApplicable') else '') + (f'、違い {len(bad)}' if bad else ''))
    return d, bad

def coverage(surface):
    """A と B"""
    bad, S = [], REQ['surface']; rids = {r['id'] for r in REQ['requirements']}
    for kind, have in surface.items():
        for x in sorted(set(have) - set(S[kind])): bad.append(f'A 分類されていない（{kind}）: {x}')
        for x in sorted(set(S[kind]) - set(have)): bad.append(f'A もう無い（{kind}）: {x}')
        for x, v in S[kind].items():
            if v not in rids and not (v[:1] in '-+' and len(v) > 2): bad.append(f'A 分類の書き方が違う: {x}')
    done = {}
    for c in CASES: done.setdefault(c['req'], set()).add(c['op'])
    for r in rids - set(done): bad.append(f'B 事例の無い要件: {r}')
    keys = {o['key'] for o in OPS}; T = REQ['traits']
    domain = {**{r: keys for r in ('R01', 'R07', 'R08', 'R18', 'R19')}, 'R02': {o['key'] for o in OPS if o['params']}, 'R12': set(T['publishing']), 'R11': set(T['rebuild']), 'R16': set(T['sweeping']), 'R22': set(T['preview']), 'R17': {k for k in keys if k.startswith('DELETE ')}}
    for r, want in domain.items():
        for k in sorted(want - done.get(r, set())): bad.append(f'B {r} の事例が無い操作: {k}')
    cov = {c['op']: set(c['want'].get('covers') or []) for c in CASES if c['req'] == 'R02'}
    for o in OPS:
        for p in set(o['params']) - cov.get(o['key'], set()): bad.append(f'B R02 の事例が無い引数: {o["key"]} {p}')
    for x in sum((T[k] for k in ('rebuild', 'publishing', 'sweeping')), []) + list(T['preview']):
        if x not in keys: bad.append(f'B 性質の表にあるが、操作に無い: {x}')
    return bad

if __name__ == '__main__':
    a = sys.argv[1:]; out = a.pop(1) if a[:1] == ['--report'] else None; a = a[1:] if out else a
    res = [check(p) for p in a]; bad = sum((b for _, b in res), [])
    surf = next((d['surface'] for d, _ in res if d.get('surface')), None)
    if surf: bad += coverage(surf)
    for b in bad[:40]: print('  ✗ ' + b)
    if len(bad) > 40: print(f'  … ほか {len(bad) - 40}')
    if out and not bad:
        per = {}
        for c in CASES: per.setdefault(c['req'], []).append(c)
        L = ['# CLI と MCP が同じことをできることの確かめ', '', '<!-- verify.py --report の生成物。手で編集しない -->', '', f'- 事例の表 `cases.json`（SHA-256 `{DIGEST[:16]}…`）: {len(CASES)} 事例・{len(OPS)} 操作']
        L += [f'- {d["implementation"]}: {len(d["observed"])} 事例を実施し、すべて合致' + (f'（この経路の対象外 {len(d["notApplicable"])}: ' + '・'.join(sorted(set(d['notApplicable'].values()))) + '）' if d.get('notApplicable') else '') for d, _ in res]
        L += ['', '## 要件と事例', '', '| 要件 | 何について | 満たすこと | 事例 |', '| --- | --- | --- | --- |'] + [f'| {r["id"]} | {r["over"]} | {r["must"]} | {len(per[r["id"]])} |' for r in REQ['requirements']]
        S = REQ['surface']; L += ['', '## CLI の機能の行き先', '', '| CLI | 要件・代わり |', '| --- | --- |']
        for k, pre in (('generatedFlags', '`--{}`'), ('globalFlags', '`--{}`'), ('commands', '`mtb {}`')): L += [f'| {pre.format(x)} | {("対象外: " + v[1:]) if v[0] == "-" else ("組み合わせ: " + v[1:]) if v[0] == "+" else v} |' for x, v in S[k].items()]
        L += ['', '## わざと違えているところ', '', '| | 何を | なぜ |', '| --- | --- | --- |'] + [f'| {d["id"]} | {d["what"]} | {d["why"]} |' for d in REQ['deviations']]
        open(out, 'w').write('\n'.join(L) + '\n'); print('報告を書きました:', out)
    sys.exit(1 if bad else 0)
