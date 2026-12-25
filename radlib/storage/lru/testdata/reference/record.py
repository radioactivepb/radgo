"""Print libCacheSim's hit counts on the trace of reference_test.go.

    python3 -m venv venv && venv/bin/pip install libcachesim==0.3.5
    RADLIB_LRU_TRACE=/tmp/trace.txt go test -run TestReferenceHits ./radlib/storage/lru
    venv/bin/python -I radlib/storage/lru/testdata/reference/record.py /tmp/trace.txt

libCacheSim runs as a separate program; none of its code is here.
"""

import sys

from libcachesim import ARC, LRU, Request
from libcachesim import libcachesim_python as m

# The paper's S3-FIFO: a small queue of a tenth, ghost keys for the rest,
# and a move to the main queue after two hits.
S3 = "small-size-ratio=0.10,ghost-size-ratio=0.90,move-to-main-threshold=2"


def s3fifo(size):
    params = m.CommonCacheParams(cache_size=size, hashpower=20)
    return m.S3FIFOv0_init(params, S3)


keys = [int(line) for line in open(sys.argv[1])]
for size in (100, 500, 1000, 3000, 8000):
    for name, cache in (("lru", LRU(cache_size=size)), ("arc", ARC(cache_size=size)), ("s3fifo", s3fifo(size))):
        req = Request()
        req.obj_size = 1
        hits = 0
        for key in keys:
            req.obj_id = key + 1
            hits += cache.get(req)
        print(name, size, hits, flush=True)
