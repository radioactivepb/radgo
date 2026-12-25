# Test data derived from web-platform-tests

`referrer-policy.json` is derived from web-platform-tests
(https://github.com/web-platform-tests/wpt, commit
23075b0cdb0eddac0af9e66eea004877ddc7d614): the scenario tables of
`referrer-policy/{,4K,4K+1,4K-1}/gen/top.{http-rp,meta}/*/fetch.*.html`,
extracted by `rp_extract.py`. Copyright © web-platform-tests contributors,
used under the 3-Clause BSD License; the upstream licence text, unmodified
from LICENSE.md at that commit, is in `LICENSE.md` beside this file.

`rp_extract.py` is radlib's own extraction script, not taken from
web-platform-tests. No other file in web/fetch derives from
web-platform-tests.
