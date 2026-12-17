// gen.mjs records node-semver's answers for corpus.json and seeded
// mutations of it, for text/semver's conformance test (node_test.go).
//
// Usage, from this directory, with semver@7.7.2 unpacked somewhere:
//
//	npm pack semver@7.7.2 && tar xzf semver-7.7.2.tgz   # in a scratch dir
//	SEMVER_DIR=/scratch/package SEMVER_GITHEAD=$(npm view semver@7.7.2 gitHead) \
//		node gen.mjs > ../node.json
//
// The output depends only on corpus.json, the seed below and the
// node-semver version, so a rerun gives identical bytes.
import { createRequire } from 'node:module'
import { readFileSync } from 'node:fs'

const dir = process.env.SEMVER_DIR
if (!dir) {
  console.error('set SEMVER_DIR to an unpacked semver@7.7.2 package')
  process.exit(2)
}
const require = createRequire(dir + '/')
const semver = require(dir)
const pkg = JSON.parse(readFileSync(dir + '/package.json', 'utf8'))
const corpus = JSON.parse(readFileSync(new URL('./corpus.json', import.meta.url), 'utf8'))

const SEED = 343
let state = SEED
const rand = () => { // mulberry32
  state = (state + 0x6D2B79F5) | 0
  let t = state
  t = Math.imul(t ^ (t >>> 15), t | 1)
  t ^= t + Math.imul(t ^ (t >>> 7), t | 61)
  return ((t ^ (t >>> 14)) >>> 0) / 4294967296
}
const pick = a => a[Math.floor(rand() * a.length)]
const ALPHA = '0123456789.-+xX*v=<>~^| abz'
const mutate = s => {
  const n = 1 + Math.floor(rand() * 3)
  for (let k = 0; k < n; k++) {
    const i = Math.floor(rand() * (s.length + 1))
    switch (Math.floor(rand() * 4)) {
      case 0: s = s.slice(0, i) + pick(ALPHA) + s.slice(i); break
      case 1: s = s.slice(0, i) + s.slice(i + 1); break
      case 2: s = s.slice(0, i) + s.slice(i, i + 3) + s.slice(i); break
      default: s = s.slice(0, i) + pick(ALPHA) + s.slice(i + 1)
    }
  }
  return s
}
const uniq = a => [...new Set(a)]

const parse = (s, loose) => {
  try {
    const v = new semver.SemVer(s, { loose })
    return { version: v.version, build: v.build.join('.') }
  } catch {
    return null
  }
}

const versions = uniq([
  ...corpus.versions,
  ...Array.from({ length: 3000 }, () => mutate(pick(corpus.versions))),
])
const outVersions = versions.map(s => ({ in: s, npm: parse(s, false), loose: parse(s, true) }))

const outCompare = []
for (const a of corpus.compare) {
  for (const b of corpus.compare) {
    outCompare.push([a, b, semver.compare(a, b), semver.compareBuild(a, b)])
  }
}

const outInc = corpus.inc.map(([v, release, preid]) => {
  let out = null
  try {
    out = semver.inc(v, release, preid)
  } catch {
    out = null
  }
  return { v, release, preid: preid || '', out }
})

const ranges = uniq([
  ...corpus.ranges,
  ...Array.from({ length: 3000 }, () => mutate(pick(corpus.ranges))),
])
const testVersions = corpus.rangeVersions.map(s => new semver.SemVer(s))
const outRanges = []
for (const s of ranges) {
  for (const loose of [false, true]) {
    for (const includePrerelease of [false, true]) {
      let out = null
      let sat = ''
      try {
        const r = new semver.Range(s, { loose, includePrerelease })
        out = r.range
        sat = testVersions.map(v => (r.test(v) ? '1' : '0')).join('')
      } catch {
        out = null
      }
      outRanges.push({ in: s, loose, includePrerelease, out, sat })
    }
  }
}

process.stdout.write(JSON.stringify({
  generator: {
    node: process.version,
    semver: pkg.version,
    gitHead: pkg.gitHead || process.env.SEMVER_GITHEAD || '',
    seed: SEED,
  },
  rangeVersions: corpus.rangeVersions,
  versions: outVersions,
  compare: outCompare,
  inc: outInc,
  ranges: outRanges,
}, null, 0) + '\n')
