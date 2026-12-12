#!/usr/bin/env python3
"""Synthetic schema-v2 UI scenarios. No accounts, tokens or vendor calls."""
from copy import deepcopy
from pathlib import Path
import json

BASE = 1_800_000_000
OUT = Path(__file__).parent / 'fixtures'


def quota(key, label, bp, hours, *, group='Included quotas', pool=None, overview=True, status=None):
    state = status or ('rate_limited' if bp == 0 else 'ok')
    result = dict(windowId=key, label=label, windowKind='rolling', remaining=bp, limit=10000,
                  unit='basis_points', percentRemainingBp=bp, resetAt=BASE + int(hours * 3600),
                  status=state, isBlocking=True, isUnlimited=False,
                  display=dict(valueText=f'{bp / 100:g}% left', kind='percent', role='model_quota' if pool else 'quota',
                               statusText='Limited' if state == 'rate_limited' else 'Available',
                               tone='danger' if bp == 0 else 'warning' if bp <= 2000 else 'success',
                               overview=overview, groupTitle=group))
    if pool: result['poolId'] = pool
    return result


def balance(key, amount, currency='USD', *, overview=False, unlimited=False):
    return dict(windowId=key, label='Extra credits' if unlimited else 'Available balance', windowKind='prepaid',
                remaining=0, unit='credits' if unlimited else 'cents', status='ok', isBlocking=False,
                isUnlimited=unlimited,
                display=dict(valueText='Unlimited' if unlimited else f'{amount} {currency}',
                             kind='status' if unlimited else 'amount', role='balance', statusText='Available',
                             tone='success', overview=overview, groupTitle='Balances',
                             **({} if unlimited else dict(amount=amount, currency=currency))))


def sub(provider, name, windows, status='ok', account='personal', message='Available quota; amounts and limits shown separately', omitted=0):
    quota_title = {'openai.codex': 'Codex', 'kimi.coding_plan': 'Kimi Coding Plan',
                   'opencode.go': 'OpenCode Go', 'xai.grok': 'Grok',
                   'deepseek.api': 'DeepSeek API',
                   'ollama.cloud': 'Ollama'}.get(provider.rsplit('.', 1)[0], 'Usage quotas')
    for window in windows:
        if window['display']['groupTitle'] == 'Included quotas':
            window['display']['groupTitle'] = quota_title
    return dict(providerId=provider, accountId=account, name=name, status=status, source='demo',
                lastUpdatedAt=BASE - 80, message=message, limits=windows, omittedWindows=omitted)


mixed = dict(schemaVersion=2, snapshotId=100, generatedAt=BASE, subscriptions=[
    sub('openai.codex.personal', 'ChatGPT Plus / Personal', [quota('5h', '5-hour limit', 5700, 2.5), quota('7d', 'Weekly limit', 8200, 96), balance('credits', '12.34')]),
    sub('kimi.coding_plan.personal', 'Kimi Coding Plan / Allegretto', [quota('monthly', 'Shared monthly quota', 7300, 200), quota('coding', 'Monthly coding quota', 1800, 200), balance('extra', '8.50', 'CNY')]),
    sub('opencode.go.work', 'OpenCode Go Plus / Work', [quota('5h', '5-hour limit', 0, .75), quota('weekly', 'Weekly limit', 6400, 50), quota('monthly', 'Monthly limit', 7500, 300, overview=False)], status='rate_limited', message='5-hour quota exhausted; waiting for reset'),
    sub('xai.grok.personal', 'Grok / SuperGrok', [quota('grok_4', 'Grok 4', 9200, 5, group='Grok 4', pool='grok_4'), quota('grok_4_expert', 'Grok 4 Expert', 9200, 5, group='Grok 4', pool='grok_4', overview=False), quota('reasoning', 'Reasoning', 0, 7, group='Reasoning', pool='reasoning'), quota('image', 'Image generation', 4200, 12, group='Image generation', pool='images', overview=False)], message='Some model pools limited; other pools available', omitted=5),
    sub('deepseek.api.personal', 'DeepSeek API / Personal', [balance('balance', '0.0001', 'CNY', overview=True)], message='Exact wallet balance; no percentage progress'),
    sub('ollama.cloud.personal', 'Ollama Cloud / Pro', [quota('session', 'Session usage', 8700, 4), balance('credits', '0', unlimited=True, overview=True)]),
    sub('openai.codex.work', 'ChatGPT Pro / 工作账号', [quota('5h', '5-hour limit', 20, 1), quota('7d', 'Weekly limit', 2700, 48)], account='work', message='工作账号的用量已同步'),
])
limited = deepcopy(mixed)
for account in limited['subscriptions']:
    account.update(status='rate_limited', message='Included quota exhausted. Check web console.')
    for window in account['limits']:
        if window['isBlocking']:
            window.update(status='rate_limited', percentRemainingBp=0, remaining=0)
            window['display'].update(valueText='0% left', statusText='Limited', tone='danger')
auth = deepcopy(mixed)
for account in auth['subscriptions']:
    account.update(status='auth_required', message='Sign in or update credentials via the web console', lastUpdatedAt=BASE - 7200)
    for window in account['limits']:
        window.update(status='auth_required')
        window['display'].update(statusText='Sign in', tone='warning')
auth['subscriptions'][1]['limits'] = []
auth['subscriptions'][1]['message'] = '请在网页控制台更新登录凭据'
stale = deepcopy(mixed)
for account in stale['subscriptions']:
    account.update(status='stale', lastUpdatedAt=BASE - 26 * 3600, message='Refresh failed; showing last successful data')
    for window in account['limits']:
        if 'resetAt' in window: window['resetAt'] = BASE - 1200
        window['display'].update(statusText='Cached', tone='warning')
stress = deepcopy(mixed)
stress['subscriptions'][0].update(name='ChatGPT / Very long subscription account name', omittedWindows=12)
stress_groups = ('Codex', 'Code review', 'Reasoning', 'Image generation')
stress['subscriptions'][0]['limits'] = [
    quota(f'model_{i}', f'Model {i + 1} / very long shared quota window name', 5 + i * 1311, i + 1,
          group=stress_groups[i // 2], pool=f'pool_{i // 2}', overview=i < 2) for i in range(8)]
stress['subscriptions'][0]['limits'][-1].update(unit='status', windowKind='informational', isBlocking=False)
stress['subscriptions'][0]['limits'][-1]['display'].update(valueText='Included in the subscription plan. See web console for details.', kind='text', role='info', groupTitle='Additional information')
empty = dict(schemaVersion=2, snapshotId=101, generatedAt=BASE, subscriptions=[])
OUT.mkdir(exist_ok=True)
for name, snapshot in dict(mixed=mixed, limited=limited, auth=auth, stale=stale, stress=stress, empty=empty).items():
    (OUT / f'{name}.json').write_text(json.dumps(snapshot, indent=2, ensure_ascii=False) + '\n', encoding='utf-8')
print('Generated six synthetic scenarios with all six provider brands.')
