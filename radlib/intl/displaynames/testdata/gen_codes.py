#!/usr/bin/env python3
# gen_codes.py CLDR_DIR OUT.json: the codes node_displaynames.js tries.
import json, sys
M = sys.argv[1] + '/main/en/'
def load(f, *path):
    d = json.load(open(M + f))['main']['en']
    for p in path: d = d[p]
    return d
L = load('languages.json', 'localeDisplayNames', 'languages')
S = load('scripts.json', 'localeDisplayNames', 'scripts')
T = load('territories.json', 'localeDisplayNames', 'territories')
C = load('currencies.json', 'numbers', 'currencies')
strip = lambda ks: sorted({k.split('-alt-')[0] for k in ks})
langs = strip(L)
scripts = strip(S) + ['Latn', 'Zzzz', 'Qaaa', 'Xxxx', 'latn', 'LATN', 'Abcd', 'abc', 'abcde', '1abc', 'Latin']
regions = strip(T) + ['BU', 'DD', 'FX', 'TP', 'YD', 'ZR', 'SU', 'YU', 'CS', 'AN', 'UK', 'DY', 'HV', 'NH', 'RH', 'VD', 'QO', 'AA', 'XX', 'XA', 'XB', 'QM', 'QZ', 'AC', 'CP', 'DG', 'EA', 'IC', 'TA', '999', '000', 'us', 'Us', 'uS', 'cn', 'U', 'USA', '1234', '12', '0']
currencies = sorted(set(C) | {'usd', 'eur', 'ZZZ', 'XXX', 'BTC', 'aaa', 'AaA', 'XAU', 'XAG', 'XTS', 'CNH', 'CNX', 'ADP', 'BYR', 'DEM', 'FRF', 'XEU', 'SUR', 'TRL', 'VEF', 'ZWL', 'ZWR', 'ZMK', 'YUM', 'YUD', 'MXV', 'CLF', 'COU', 'USN', 'USS', 'UYI', 'VED', 'XSU', 'XUA', 'ARL', 'ESB', 'US', 'USDD', '12A', '1AB'})
cal = ['gregory', 'Gregory', 'gre', 'gregorian', 'buddhist', 'ethioaa', 'ethiopic', 'ethiopic-amete-alem', 'islamicc', 'islamic', 'islamic-civil', 'islamic-rgsa', 'islamic-tbla', 'islamic-umalqura', 'iso8601', 'roc', 'chinese', 'dangi', 'hebrew', 'indian', 'japanese', 'persian', 'coptic', 'abc', 'abc-def', 'foo', 'x-y', 'a', 'ab', 'abcdefghi', 'ab_c', 'dangi-', 'generic']
fields = ['era', 'year', 'quarter', 'month', 'weekOfYear', 'weekday', 'day', 'dayPeriod', 'hour', 'minute', 'second', 'timeZoneName', 'Era', 'week', 'dayperiod', 'zone', 'timezone', 'dayOfYear', '']
base = ['en', 'fr', 'zh', 'sr', 'pt', 'es', 'de', 'ca', 'ar', 'ja', 'ko', 'az', 'uz', 'pa', 'ru', 'it', 'nl', 'sv', 'nb', 'no', 'sh', 'iw', 'in', 'ji', 'jw', 'mo', 'cmn', 'yue', 'und', 'root', 'tlh', 'xx', 'ia', 'sw', 'ro', 'ms', 'fa', 'ps', 'ku', 'mn', 'ha', 'yo', 'af', 'nds', 'hi', 'bn', 'th', 'tr', 'vi', 'el', 'he', 'pl', 'uk', 'cs', 'hu', 'fi', 'da', 'id', 'fil', 'tl']
scr = ['Latn', 'Hans', 'Hant', 'Cyrl', 'Arab', 'Jpan', 'Kore', 'Deva', 'Grek', 'Hebr', 'Thai', 'Zzzz', 'Brai', 'latn', 'Qaaa']
reg = ['US', 'GB', 'CA', 'AU', 'FR', 'DE', 'CH', 'AT', 'BE', 'CN', 'TW', 'HK', 'MO', 'SG', 'BR', 'PT', 'MX', 'ES', '419', '001', '150', 'AR', 'CO', 'IN', 'PK', 'AF', 'IR', 'IQ', 'EG', 'MA', 'RS', 'ME', 'BA', 'HR', 'XK', 'UN', 'ZZ', 'XX', '029', 'EU', 'BU', 'UK', 'DD']
var = ['1996', '1901', 'POSIX', 'posix', 'valencia', 'oxendict', 'fonipa', 'pinyin', 'scotland', 'rozaj', 'biske', '1996-1901', 'fonipa-1996', 'abcde', 'a1b2c3', '1abc', 'ROZAJ-BISKE']
tags = set(langs) | set(base)
for b in base:
    for r in reg: tags.add(b + '-' + r)
    for s in scr: tags.add(b + '-' + s)
for b in base[:20]:
    for s in scr[:8]:
        for r in reg[:12]: tags.add(b + '-' + s + '-' + r)
    for v in var:
        tags.add(b + '-' + v); tags.add(b + '-US-' + v); tags.add(b + '-Latn-' + v); tags.add(b + '-Latn-DE-' + v)
tags |= {'en-u-ca-gregory', 'pt-BR-x-foo', 'x-foo', 'i-klingon', 'art-lojban', 'zh-cmn', 'zh-yue', 'sr-RS-Latn', 'en--US', 'en-', 'e', 'EN', 'FR-ca', 'fr-fr', 'en-latn-us', 'de-DE-u-co-phonebk', 'en-t-hi', 'en-a-bbb', '', 'en_US', 'sr_Latn_RS', 'zh_Hant', '123', 'en-123', 'es-419', 'en-0001', 'und-US', 'und-Latn', 'und-Latn-US', 'und-1996', 'root-US', 'ROOT', 'Root', 'ja-Jpan-JP', 'sgn-US', 'sgn-BR', 'sgn-FR', 'ase', 'cel-gaulish', 'no-bok', 'no-nyn', 'zh-guoyu', 'zh-hakka', 'zh-xiang', 'en-GB-oed', 'sl-rozaj-biske', 'sl-nedis', 'de-CH-1901', 'de-1901-1996', 'de-1996-1901'}
json.dump({'language': sorted(tags), 'region': regions, 'script': scripts, 'currency': currencies, 'calendar': cal, 'dateTimeField': fields}, open(sys.argv[2], 'w'))
