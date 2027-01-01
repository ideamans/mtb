#!/usr/bin/env python3
"""抽象要件（requirements.json）と操作の定義から、事例の表（cases.json）を導く。

  python3 conformance/generate.py [mtb-pro の spec.json]   （既定は ../../mtb-plugin-pro/spec.json）

ここが「正しい答え」を決める唯一の場所。CLI（Go）にも MCP（Perl）にも頼らず、定義と要件だけから期待を組み立てる。
事例: call（何を頼むか）・replies（Data API が順に返すもの）・want（届くべき要求・結末・値・警告）。

結末（outcome）: ok / refused（手元で断った・取り出せない）/ rejected（サーバーが断った）/ publish_failed（保存はできたが書き出せない）
"""
import base64, hashlib, json, os, re, sys
HERE = os.path.dirname(os.path.abspath(__file__)); ROOT = os.path.dirname(HERE)
REQ = json.load(open(f'{HERE}/requirements.json')); TR = REQ['traits']
CORE = json.load(open(f'{ROOT}/internal/spec/spec.json'))
PRO = json.load(open(sys.argv[1] if len(sys.argv) > 1 else f'{ROOT}/../mtb-plugin-pro/spec.json'))
OK = {'status': 200, 'body': '{"id":1}'}
cases = []
def add(req, name, op, call, replies, requests, outcome='ok', **want):
    cases.append({'id': f'{req}/{name}', 'req': req, 'op': op and op['key'], 'call': ({'operation': op['id']} if op and 'operation' not in call else {}) | call, 'replies': replies,
                  'want': {'requests': requests, 'outcome': outcome, **want}})

# ---- 操作 ----
ops = []
for src, spec in (('core', CORE), ('pro', PRO)):
    for c in spec['commands']:
        for i, o in enumerate(c['ops']):
            ops.append({'id': '.'.join(c['command']), 'key': o['method'] + ' ' + o['path'], 'method': o['method'], 'path': o['path'], 'variant': i, 'nvar': len(c['ops']), 'src': src,
                        'pp': o.get('pathParams') or [], 'q': o.get('query') or [], 'b': o.get('body') or []})
assert len({o['key'] for o in ops}) == len(ops)
def isobj(p): return p['type'] == 'object' and not p.get('repeated')
def isfile(p): return p['type'] == 'file'
def name(o): return o['id'] + (f'#{o["variant"]}' if o['nvar'] > 1 else '')
def j(v): return json.dumps(v, ensure_ascii=False, sort_keys=True)
T = '値 <b>&amp;</b> <$mt:BlogName$> 🚀 + 50% \'"\\ a=b&c=d;\n2行目'
def pathval(p, n): return 11 + n if p['type'] == 'integer' else f'my-{p["name"].replace("_", "-")}-{n}'
def paths(o): return {p['name']: pathval(p, n) for n, p in enumerate(o['pp'])}
def url(o, pv): return re.sub(r'\{(\w+)\}', lambda m: str(pv[m[1]]), o['path'])
def sample(p, n):
    """引数ごとに違う値。取り違え（A の値が B に入る）も見つかるようにする。(渡す値, 届くべき値の列)"""
    if p.get('repeated'):
        v = (p.get('enum') or [f'r{n}a', f'r{n}b'])[:2]; return v, v
    if p['type'] == 'object': v = {'name': f'{n}:{T}', 'n': n, 'zero': 0, 'yes': True, 'no': False, 'null': None, 'empty': '', 'nest': {'list': [{'id': n}, 'x']}}; return v, [j(v)]
    if p['type'] == 'array': v = [{'id': n, 'label': T}]; return v, [j(v)]
    if p['type'] == 'boolean': return True, ['true']
    if p['type'] in ('integer', 'number'): v = int(p['enum'][-1]) if p.get('enum') and str(p['enum'][-1]).isdigit() else 100 + n; return v, [str(v)]
    if p.get('enum'): return p['enum'][n % len(p['enum'])], [p['enum'][n % len(p['enum'])]]
    v = f'{p["name"]}:{n}:{T}'; return v, [v]
FILE = bytes(range(256)) + 'ファイル'.encode() + b'\r\n\x00end'
def f(n, c=FILE): return {'name': n, 'base64': base64.b64encode(c).decode()}
def wf(n, c=FILE): return {'name': n, 'sha256': hashlib.sha256(c).hexdigest()}
def req(method, path, params=None, **k): return {'method': method, 'path': path, 'params': {a: ([str(x) for x in b] if isinstance(b, list) else [str(b)]) for a, b in (params or {}).items()}, **k}
def split(o): return [('params', p) for p in o['q']] + [('body', p) for p in o['b'] if not isfile(p)]
SITE = {'status': 200, 'body': '{"id":11,"name":"本番 サイト","url":"https://example.com/site/"}'}
LINTY = {'page', 'role', 'template', 'templatemap', 'content_field', 'content_data', 'entry'}

def base(o, intent=True):
    """その操作を最小限で成り立たせる頼み方と、届くべき要求の列。入れ物を壊す操作は名前を添え、名前を引く要求が先に届く"""
    pv = paths(o); call = {'params': dict(pv)}; pre, rep = [], []
    if o['key'] in TR['sweeping']: call['confirm'] = '本番 サイト'; pre = [req('GET', f'/sites/{pv["site_id"]}')]; rep = [SITE]
    if o['key'] in TR['preview']: call['body'] = {TR['preview'][o['key']]: {'name': 'x'}}
    if intent: call['intent'] = True
    return call, pre, rep, {k: [j(v)] for k, v in call.get('body', {}).items()}
def main(o, params=None, **k): return req(o['method'], url(o, paths(o)), params, **k)

for o in ops:
    call, pre, rep, fixed = base(o); nm = name(o)
    native = any(p['name'] == 'fields' for p in o['q'])
    warn = [] # 最小の頼みで出る警告は無い
    # R01
    add('R01', nm, o, call, rep + [OK], pre + [main(o, fixed)], value={'id': 1}, warnings=warn)
    # R02: すべての引数を同時に。値は引数ごとに違う
    c = json.loads(json.dumps(call)); want = {}
    for n, (where, p) in enumerate(split(o)):
        v, w = sample(p, n); c.setdefault(where, {})[p['name']] = v; want[p['name']] = w
    if want: add('R02', nm, o, c, rep + [OK], pre + [main(o, want)], covers=sorted(want))
    # R03・R04
    for p in o['pp']:
        if o['variant'] == 0 and o['nvar'] > 1: break     # 欠ければもう一方の形になる（R01 が確かめる）
        c = json.loads(json.dumps(call)); del c['params'][p['name']]; add('R03', f'{nm}/{p["name"]}', o, c, [], [], 'refused')
    for p in o['pp']:
        if p['type'] == 'integer': c = json.loads(json.dumps(call)); c['params'][p['name']] = '1x'; add('R04', f'{nm}/{p["name"]}', o, c, [], [], 'refused')
    # R05
    for p in filter(isobj, o['b']):
        c = json.loads(json.dumps(call)); c['body'] = {p['name']: {'keep': '残る', 'name': '前'}}
        c['set'] = {f'{p["name"]}.name': T, f'{p["name"]}.nest.deep': {'a': [1, True, None]}, f'{p["name"]}.n': 0}
        add('R05', f'{nm}/{p["name"]}', o, c, rep + [OK], pre + [main(o, {p['name']: j({'keep': '残る', 'name': T, 'nest': {'deep': {'a': [1, True, None]}}, 'n': 0})})])
        c = json.loads(json.dumps(call)); c.pop('body', None); c['setFile'] = {f'{p["name"]}.text': T * 3}
        add('R05', f'{nm}/{p["name"]}/中身をファイルから', o, c, rep + [OK], pre + [main(o, {p['name']: j({'text': T * 3})})])
    # R07・R08
    doc = {'id': 7, 'title': T, 'items': [{'id': 8, 'title': 'あ', 'x': 1}, {'id': 9}], 'totalResults': 2}
    R = {'status': 200, 'body': json.dumps(doc)}
    c = call | {'fields': 'id,title'}
    add('R07', nm, o, c, rep + [R], pre + [main(o, fixed | ({'fields': ['id,title']} if native else {}))], value=doc if native else doc | {'items': [{'id': 8, 'title': 'あ'}, {'id': 9}]})
    add('R08', nm, o, call | {'extract': 'items.0.title'}, rep + [R], pre + [main(o, fixed)], text='あ')
    # R18
    c = json.loads(json.dumps(call)); c.pop('intent', None); c['dry_run'] = True
    add('R18', nm, o, c, [], [], mentions=[o['method'], url(o, paths(o))] + [x for v in fixed.values() for x in []])
    # R19
    st = [400, 403, 404, 409, 500][len(cases) % 5]; msg = f'だめ <{nm}> "{st}"'
    add('R19', nm, o, call, rep + [{'status': st, 'body': json.dumps({'error': {'code': st, 'message': msg}})}], pre + [main(o, fixed)], 'rejected', status=st, message=msg)
    # R10
    if {'limit', 'offset'} <= {p['name'] for p in o['q']}:
        def page(off, lim, items, total, **x): return main(o, {'limit': lim, 'offset': off}), {'status': 200, 'body': json.dumps({'items': items, 'totalResults': total, **x})}
        its = [{'id': n} for n in range(5)]
        a, b = zip(page(0, 2, its[:2], 5, note='x'), page(2, 2, its[2:4], 5), page(4, 2, its[4:], 5))
        add('R10', nm, o, {'params': paths(o) | {'limit': 2}, 'all': True}, list(b), list(a), value={'items': its, 'totalResults': 5, 'note': 'x'})
    # R11
    if o['key'] in TR['rebuild']:
        def rb(rest, st='S1'): return {'status': 200, 'body': json.dumps({'status': 'Rebuilding', 'restIds': rest, 'startTime': st})}
        k = {'ids': '1,2,3'}; c = {'params': k, 'wait': True}
        add('R11', nm + '/終わるまで', o, c, [rb('3,2'), rb('3'), rb('')], [main(o, k), main(o, {'ids': '3,2', 'startTime': 'S1'}), main(o, {'ids': '3', 'startTime': 'S1'})], value={'status': 'Rebuilding', 'restIds': '', 'startTime': 'S1'})
        add('R11', nm + '/進まない', o, c, [rb('3,2')] * 4, [main(o, k)] + [main(o, {'ids': '3,2', 'startTime': 'S1'})] * 3, 'publish_failed', message='3')
        add('R11', nm + '/頼まなければ1回', o, {'params': k}, [rb('3,2')], [main(o, k)])
    # R12
    if o['key'] in TR['publishing']:
        def logs(lim): return req('GET', f'/sites/{paths(o)["site_id"]}/logs', {'level': 'error', 'sortBy': 'created_on', 'sortOrder': 'descend', 'limit': lim, 'fields': 'id,level,message'})
        def lr(*ids): return {'status': 200, 'body': json.dumps({'items': [{'id': i, 'level': 'error', 'message': f'エラー{i}'} for i in ids]})}
        seq = [logs(1), main(o, fixed), logs(50)]; c = call | {'verify_publish': True}
        add('R12', nm + '/増えない', o, c, [lr(5), OK, lr(5, 4)], seq, value={'id': 1})
        add('R12', nm + '/増えた', o, c, [lr(5), OK, lr(7, 6, 5)], seq, 'publish_failed', message='エラー7', value={'id': 1})
    # R13〜R15
    fp = next(filter(isfile, o['b']), None)
    if fp:
        other = {p['name']: sample(p, n) for n, p in enumerate(o['b']) if not isfile(p)}
        c = call | {'file': f('ロゴ a+b.png'), 'body': {k: v[0] for k, v in other.items()}}
        add('R14', nm, o, c, rep + [OK], pre + [main(o, {k: v[1] for k, v in other.items()}, file=wf('ロゴ a+b.png'))])
        haspath = any(p['name'] == 'path' for p in o['b'])
        fs = [f('a.css', b'A'), f('icons/b.svg', b'B'), f('.DS_Store', b'x'), f('.git/c', b'x'), f('icons/deep/d.png', FILE)]
        sent = [('a.css', '/t', b'A'), ('b.svg', '/t/icons', b'B'), ('d.png', '/t/icons/deep', FILE)]
        c = call | {'files': fs} | ({'body': {'path': '/t'}} if haspath else {})
        want = [main(o, {'path': p} if haspath else {}, file=wf(n, b)) for n, p, b in sent]
        add('R15', nm, o, c, [{'status': 200, 'body': json.dumps({'id': n})} for n in (1, 2, 3)], want, value={'items': [{'id': 1}, {'id': 2}, {'id': 3}], 'totalResults': 3})
        add('R15', nm + '/途中で失敗', o, c, [OK, {'status': 409, 'body': '{"error":{"code":409,"message":"already exists"}}'}], want[:2], 'rejected', status=409, message='already exists')
        if o['path'].endswith('/assets/upload'):
            site = 11; c = {'params': paths(o), 'body': {'path': '/img'} | ({} if o['pp'] else {'site_id': site}), 'file': f('a.png'), 'replace': True, 'intent': True}
            find = [req('GET', f'/sites/{site}', {'fields': 'url'}), req('GET', f'/sites/{site}/assets', {'search': 'a.png', 'searchFields': 'file_name', 'fields': 'id,url', 'limit': 100})]
            up = main(o, {'path': '/img'} | ({} if o['pp'] else {'site_id': site}), file=wf('a.png'))
            al = lambda *u: {'status': 200, 'body': json.dumps({'items': [{'id': str(i + 40), 'url': x} for i, x in enumerate(u)]})}
            add('R13', nm + '/消してから置く', o, c, [SITE, al('https://example.com/site/old/a.png', 'https://example.com/site/img/a.png'), OK, OK], find + [req('DELETE', f'/sites/{site}/assets/41'), up])
            add('R13', nm + '/別の場所の同名は残す', o, c, [SITE, al('https://example.com/site/old/a.png'), OK], find + [up])
    # R16・R17
    if o['key'] in TR['sweeping']:
        for lab, x in (('名前なし', None), ('名前違い', '別のサイト')):
            c = json.loads(json.dumps(call)); c.pop('confirm'); c.update({'confirm': x} if x else {}); add('R16', f'{nm}/{lab}', o, c, rep, pre, 'refused')
        add('R16', nm + '/合っていれば届く', o, call, rep + [OK], pre + [main(o, fixed)])
    if o['method'] == 'DELETE':
        c = json.loads(json.dumps(call)); c.pop('intent'); add('R17', nm + '/明示なし', o, c, rep, pre if o['key'] in TR['sweeping'] else [], 'refused', mayskip=pre)
        add('R17', nm + '/明示あり', o, call, rep + [OK], pre + [main(o, fixed)])
    # R22
    if o['key'] in TR['preview']:
        body = TR['preview'][o['key']]; stored = {'id': 5, 'text': T}; get = o['path'][:-len('/preview')]
        filt = any(p['name'] == 'noTextFilter' for x in ops if x['key'] == 'GET ' + get for p in x['q'])
        c = {'params': paths(o)}; g = req('GET', url(o, paths(o))[:-len('/preview')], {'noTextFilter': 1} if filt else {})
        add('R22', nm + '/保存済みを添える', o, c, [{'status': 200, 'body': json.dumps(stored)}, OK], [g, main(o, {body: j(stored)})])
        add('R22', nm + '/渡せば勝つ', o, c | {'body': {body: {'text': 'mine'}}}, [OK], [main(o, {body: j({'text': 'mine'})})])

by = {name(o): o for o in ops}
ec, el = by['sites.entries.create'], by['sites.entries.list']
# R06
SP = {'site_id': 11}
for nm, c, w in (('本体の名前だけ', {'set': {'entry': 'x'}}, None), ('空の項目名', {'set': {'entry.': 'x'}}, None), ('空の段', {'set': {'entry.a..b': 'x'}}, None), ('無い本体', {'set': {'nope.a': 'x'}}, None),
                 ('値の下に入れ子', {'body': {'entry': {'a': 'v'}}, 'set': {'entry.a.b': 'x'}}, None), ('入れ子の途中は残る', {'body': {'entry': {'a': {'k': 1}}}, 'set': {'entry.a.b': 'x'}}, {'a': {'k': 1, 'b': 'x'}}),
                 ('型はそのまま', {'set': {'entry.a': 1, 'entry.b': True, 'entry.c': None, 'entry.d': [], 'entry.e': '1'}}, {'a': 1, 'b': True, 'c': None, 'd': [], 'e': '1'}), ('空の文字列', {'set': {'entry.a': ''}}, {'a': ''}), ('上書き', {'body': {'entry': {'a': 1}}, 'set': {'entry.a': 2}}, {'a': 2})):
    add('R06', nm, ec, {'params': SP} | c, [OK] if w is not None else [], [main(ec, {'entry': j(w)})] if w is not None else [], 'ok' if w is not None else 'refused')
# R09
D = {'status': 200, 'body': '{"a":{"b":[1,{"c":null}]},"s":"x","n":1.5,"t":true,"z":""}'}
for p, w in (('a.b.0', '1'), ('a.b.1.c', 'null'), ('a', {'b': [1, {'c': None}]}), ('n', '1.5'), ('t', 'true'), ('z', ''), ('nope', None), ('a.b.2', None), ('a.b.-1', None), ('a.b.x', None), ('s.x', None), ('a..b', None)):
    add('R09', p, el, {'params': SP, 'extract': p}, [D], [main(el)], *([] if w is not None else ['refused']), **({} if w is None else {'text': w} if isinstance(w, str) else {'value': w}))
# R10 の端
E = lambda items, total: {'status': 200, 'body': json.dumps({'items': items, 'totalResults': total})}
P = lambda off, lim=100: main(el, {'limit': lim, 'offset': off})
I = [{'id': 1}, {'id': 2}]
add('R10', '件数の申告が多すぎても空のページで止まる', el, {'params': SP, 'all': True}, [E(I, 9), E([], 9)], [P(0), P(2)], value={'items': I, 'totalResults': 2})
add('R10', '件数の申告が 0 でも集める', el, {'params': SP, 'all': True}, [E(I, 0), E(I, 0), E([], 0)], [P(0), P(2), P(4)], value={'items': I + I, 'totalResults': 4})
add('R10', '0件', el, {'params': SP, 'all': True}, [E([], 0)], [P(0)], value={'items': [], 'totalResults': 0})
add('R10', 'ほかの条件も毎回送る', el, {'params': SP | {'status': 'Draft', 'fields': 'id'}, 'all': True}, [E(I, 3), E([{'id': 3}], 3)], [main(el, {'limit': 100, 'offset': o, 'status': 'Draft', 'fields': 'id'}) for o in (0, 2)], value={'items': I + [{'id': 3}], 'totalResults': 3})
add('R10', '途中で断られたら失敗', el, {'params': SP, 'all': True}, [E(I, 9), {'status': 500, 'body': '{"error":{"code":500,"message":"boom"}}'}], [P(0), P(2)], 'rejected', status=500, message='boom')
# R20
add('R20', '読み取り', el, {'params': SP, 'extra': {'pluginFlag': T}}, [OK], [main(el, {'pluginFlag': T})])
add('R20', '書き込み', ec, {'params': SP, 'body': {'entry': {'title': 'x'}}, 'extra': {'pluginFlag': T}}, [OK], [main(ec, {'entry': j({'title': 'x'}), 'pluginFlag': T})])
# R21: サーバーの一覧にあるものを ID で呼ぶ
for eid, verb, route, pv, form in (('list_entries', 'GET', '/sites/:site_id/entries', {'site_id': 11}, {'limit': '3', 'search': T}), ('get_entry', 'GET', '/sites/:site_id/entries/:entry_id', {'site_id': 11, 'entry_id': 12}, {}),
                                 ('update_entry', 'PUT', '/sites/:site_id/entries/:entry_id', {'site_id': 11, 'entry_id': 12}, {'entry': j({'title': T})}), ('create_entry', 'POST', '/sites/:site_id/entries', {'site_id': 11}, {'entry': j({'title': T})}), ('delete_entry', 'DELETE', '/sites/:site_id/entries/:entry_id', {'site_id': 11, 'entry_id': 12}, {})):
    p = re.sub(r':(\w+)', lambda m: str(pv[m[1]]), route); L = {'status': 200, 'body': json.dumps({'items': [{'id': eid, 'route': route, 'verb': verb, 'version': 2}]})}
    for intent in ([False, True] if verb == 'DELETE' else [True]):
        good = verb != 'DELETE' or intent
        add('R21', eid + ('' if good else '/明示なし'), None, {'endpoint': eid, 'params': pv, 'extra': form} | ({'intent': True} if intent else {}), [OK] if good else [], [req(verb, p, form)] if good else [], 'ok' if good else 'refused', cliPrelude=[L])
# R23
def lint(key, body, word, kind='create'):
    o = by[key]; (b, v), = body.items(); call, pre, rep, _ = base(o)
    add('R23', f'{key}/{word or "正しい形"}/{j(v)[:30]}', o, call | {'body': body}, rep + [OK], pre + [main(o, {b: j(v)})], warnings=[word] if word else [])
lint('sites.entries.create', {'entry': {'text': 'x'}}, 'body'); lint('sites.entries.create', {'entry': {'text': 'x', 'body': 'y'}}, None)
lint('sites.pages.create', {'page': {'text': 'x'}}, 'body'); lint('sites.pages.create', {'page': {'title': 'x'}}, None)
lint('sites.pages.update', {'page': {'title': 'x'}}, 'folder'); lint('sites.pages.update', {'page': {'title': 'x', 'folder': {'id': 1}}}, None)
lint('sites.content-types.data.create', {'content_data': {'identifier': 'x'}}, 'basename'); lint('sites.content-types.data.create', {'content_data': {'basename': 'x'}}, None)
lint('sites.content-types.fields.create', {'content_field': {'options': {'required': True}}}, 'options'); lint('sites.content-types.fields.create', {'content_field': {'options': {'required': 1}}}, None)
lint('sites.templates.create', {'template': {'contentType': '3'}}, 'contentType'); lint('sites.templates.create', {'template': {'contentType': {'id': 3}}}, None)
lint('sites.templates.templatemaps.create', {'templatemap': {'filePath': 'x'}}, 'fileTemplate'); lint('sites.templates.templatemaps.create', {'templatemap': {'fileTemplate': 'x'}}, None)
lint('roles.create', {'role': {'permissions': ['content_type:abc']}}, 'content_type'); lint('roles.create', {'role': {'permissions': ['create_post']}}, None)
lint('sites.entries.update', {'entry': {}}, 'entry'); lint('sites.entries.update', {'entry': {'title': 'x'}}, None)
# R24
add('R24', '書き込み', ec, {'params': SP, 'body': {'entry': {'title': 'x'}}, 'note': '夏季休業 100% の登録'}, [OK], [main(ec, {'entry': j({'title': 'x'})}, note='夏季休業 100% の登録')])
# R25: 章（## の見出し）ごと。CLI の一覧にある「コマンドカタログ」（90-commands）は、MCP では操作を探す道具が代わる
def chapters(md):
    out, fence = [], False
    for l in md.split('\n'):
        if l.lstrip().startswith('```'): fence = not fence
        elif not fence and re.match(r'##? ', l): out.append([l.lstrip('# ').strip(), []]); continue
        if out: out[-1][1].append(l)
    return [(t, [re.sub(r'^#+ ', '', x).rstrip() for x in b if x.strip()]) for t, b in out if any(x.strip() for x in b)]
for doc in ('00-guide', '10-endpoints'):
    for t, lines in chapters(open(f'{ROOT}/internal/llmdocs/{doc}.md').read()): add('R25', f'{doc}/{t}', None, {'guide': t, 'cliGuide': t}, [], [], lines=lines)
pro = os.path.join(os.path.dirname(os.path.abspath(sys.argv[1] if len(sys.argv) > 1 else f'{ROOT}/../mtb-plugin-pro/spec.json')), 'llm.md')
for t, lines in chapters(open(pro).read()): add('R25', f'mtb-pro/{t}', None, {'guide': t, 'cliGuide': '拡張: mtb-pro'}, [], [], lines=lines)
# R26
K = {'entries': 'entry', 'pages': 'page', 'categories': 'category', 'folders': 'folder', 'assets': 'asset', 'templates': 'template', 'content-types': 'content_type'}
A = []
for k, t in K.items():
    A += [(k, {'site_id': 1}, {'__mode': 'list_template', 'blog_id': 1} if k == 'templates' else {'__mode': 'list', '_type': t, 'blog_id': 1}), (k, {'site_id': 1, 'id': 5}, {'__mode': 'view', '_type': t, 'blog_id': 1, 'id': 5}), (k, {}, None)]
for k, t in (('users', 'author'), ('roles', 'role')): A += [(k, {}, {'__mode': 'list', '_type': t, 'blog_id': 0}), (k, {'id': 5}, {'__mode': 'view', '_type': t, 'id': 5})]
A += [('dashboard', {}, {'__mode': 'dashboard', 'blog_id': 0}), ('dashboard', {'site_id': 3}, {'__mode': 'dashboard', 'blog_id': 3}), ('dashboard', {'id': 1}, None), ('settings', {'site_id': 3}, {'__mode': 'cfg_prefs', 'blog_id': 3}), ('settings', {}, None),
      ('sites', {}, {'__mode': 'list', '_type': 'website', 'blog_id': 0}), ('sites', {'id': 3}, {'__mode': 'dashboard', 'blog_id': 3}), ('logs', {}, {'__mode': 'list', '_type': 'log', 'blog_id': 0}), ('logs', {'site_id': 3}, {'__mode': 'list', '_type': 'log', 'blog_id': 3}), ('logs', {'id': 3}, None),
      ('content-data', {'site_id': 1}, None), ('content-data', {'site_id': 1, 'content_type_id': 3}, {'__mode': 'list', '_type': 'content_data', 'type': 'content_data_3', 'blog_id': 1}), ('content-data', {'site_id': 1, 'content_type_id': 3, 'id': 45}, {'__mode': 'view', '_type': 'content_data', 'type': 'content_data_3', 'content_type_id': 3, 'blog_id': 1, 'id': 45}), ('entries', {'site_id': '1x'}, None), ('nope', {}, None)]
for k, a, q in A: add('R26', k + '/' + (','.join(a) or 'なし') + ('' if q else '/断る'), None, {'adminUrl': {'kind': k} | a}, [], [], 'ok' if q else 'refused', **({'query': {a: str(b) for a, b in q.items()}} if q else {}))
# R27
for nm, body in (('JSON', b'{"b": 1,\n "a":"\\u3042"}'), ('CSV', '名前,値\r\nあ,1\r\n'.encode()), ('バイナリ', FILE), ('空', b'')):
    o = by['users.export' if nm != 'JSON' else 'sites.list']; add('R27', nm, o, {'params': {}, 'save': True}, [{'status': 200, 'base64': base64.b64encode(body).decode(), 'type': 'application/json' if nm == 'JSON' else 'application/octet-stream'}], [main(o)], savedSha256=hashlib.sha256(body).hexdigest())

ids = [c['id'] for c in cases]; dup = {i for i in ids if ids.count(i) > 1} if len(set(ids)) != len(ids) else set(); assert not dup, dup
out = '[\n' + ',\n'.join(json.dumps(c, ensure_ascii=False, sort_keys=True, separators=(',', ':')) for c in cases) + '\n]\n'
open(f'{HERE}/cases.json', 'w').write(out)
json.dump([{k: o[k] for k in ('key', 'id', 'src')} | {'params': sorted(p['name'] for p in o['q'] + o['b'] if not isfile(p)), 'paths': [p['name'] for p in o['pp']]} for o in ops], open(f'{HERE}/operations.json', 'w'), ensure_ascii=False, separators=(',', ':'))
from collections import Counter
print(len(ops), '操作 →', len(cases), '事例', len(out) // 1024, 'KB', dict(sorted(Counter(c['req'] for c in cases).items())))
