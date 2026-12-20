// Cross-language checks for go-superjson against superjson (JavaScript).
//   node compat.mjs fixtures      -> JSON list of {name, dedupe, text} written by superjson
//   node compat.mjs roundtrip     -> reads a JSON list of {dedupe, text}; prints superjson's
//                                    stringify(parse(text)) for each (null when parsing fails)
import SuperJSON from 'superjson';

const mode = process.argv[2];

function rng(seed) {
  let s = seed >>> 0;
  return () => {
    s = (s + 0x6d2b79f5) >>> 0;
    let t = s;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

const KEYS = ['a', 'b', 'x.y', 'a\\b', '0', '7', '10', '01', 'key', 'é', 'π.π', '', '4294967295', '-1', 'tab\t', '\\.'];
const STRINGS = ['', 'hello', 'a.b', 'ü', '😀', 'line\nbreak', '\ud800', '"q"', '\u2028'];

function generate(random, depth, pool) {
  const pick = (list) => list[Math.floor(random() * list.length)];
  const r = random();
  if (pool.length && r < 0.08) return pick(pool);
  if (depth <= 0 || r < 0.45) {
    switch (Math.floor(random() * 16)) {
      case 0: return Math.floor(random() * 2000) - 1000;
      case 1: return (random() - 0.5) * 10 ** Math.floor(random() * 40 - 20);
      case 2: return pick([NaN, Infinity, -Infinity, -0, 0, 2 ** 53 - 1, 1e21, 5e-324]);
      case 3: return pick(STRINGS);
      case 4: return undefined;
      case 5: return null;
      case 6: return random() < 0.5;
      case 7: return BigInt(Math.floor(random() * 1e6)) * BigInt(10) ** BigInt(Math.floor(random() * 20));
      case 8: return new Date(Date.UTC(1000 + Math.floor(random() * 9000), 0, 1) + Math.floor(random() * 3e10));
      case 9: return pick([/a.b/g, /x\/y/i, new RegExp(''), /[/]/msu]);
      case 10: return new URL(pick(['https://example.com/a b?x=1#f', 'http://localhost:8080/', 'mailto:me@example.com']));
      case 11: return pick([
        new Float32Array([0.1, NaN, -0, Infinity]),
        new Int16Array([1, -2, 300]),
        new Uint8Array([0, 255, 7]),
        new BigInt64Array([1n, -9007199254740993n]),
        new Uint8ClampedArray([1, 2]),
        new Float64Array([1.5, -Infinity]),
      ]);
      case 12: return pick(KEYS);
      case 13: return Math.floor(random() * 10);
      case 14: return -(2 ** 53) + Math.floor(random() * 5);
      default: return 1.5;
    }
  }
  let value;
  switch (Math.floor(random() * 6)) {
    case 0: {
      value = [];
      pool.push(value);
      const n = Math.floor(random() * 4);
      for (let i = 0; i < n; i++) value.push(generate(random, depth - 1, pool));
      break;
    }
    case 1:
    case 2: {
      value = {};
      pool.push(value);
      const n = Math.floor(random() * 4);
      for (let i = 0; i < n; i++) value[pick(KEYS)] = generate(random, depth - 1, pool);
      break;
    }
    case 3: {
      value = new Set();
      pool.push(value);
      const n = Math.floor(random() * 4);
      for (let i = 0; i < n; i++) value.add(generate(random, depth - 1, pool));
      break;
    }
    case 4: {
      value = new Map();
      pool.push(value);
      const n = Math.floor(random() * 3);
      for (let i = 0; i < n; i++) value.set(generate(random, depth - 1, pool), generate(random, depth - 1, pool));
      break;
    }
    default: {
      const cause = random() < 0.5 ? undefined : generate(random, depth - 1, pool);
      const Ctor = pick([Error, TypeError, RangeError]);
      value = cause === undefined && random() < 0.5 ? new Ctor(pick(STRINGS)) : new Ctor(pick(STRINGS), { cause });
      pool.push(value);
    }
  }
  return value;
}

function handpicked() {
  const shared = { z: 1 };
  const cyclic = { name: 'c' };
  cyclic.self = cyclic;
  const arr = [];
  arr.push(arr);
  const m = new Map([[shared, new Set([1n, new Date(0)])]]);
  return [
    ['primitives', { a: 1, b: 'two', c: true, d: null, e: [1.5, -3] }],
    ['undefined-and-numbers', { a: undefined, b: NaN, c: Infinity, d: -Infinity, e: -0, f: 0 }],
    ['date', new Date(Date.UTC(2026, 11, 20, 6, 30, 15, 123))],
    ['old-date', new Date(Date.UTC(1000, 0, 1))],
    ['bigints', [1n, -123456789012345678901234567890n, 0n]],
    ['map-object-keys', m],
    ['set', new Set(['a', 1, null, undefined])],
    ['regexps', [/a\/b/gi, /^\d+$/m, new RegExp('')]],
    ['url', new URL('https://example.com/a b?q=1')],
    ['error', new TypeError('bad', { cause: new Date(5) })],
    ['error-no-cause', new RangeError('out of range')],
    ['shared', [shared, { y: shared }, shared]],
    ['cycle', cyclic],
    ['root-cycle', arr],
    ['keys', { b: 1, 10: 2, 2: 3, 'x.y': undefined, 'a\\b': new Date(1), '': 1n }],
    ['nested', { a: { b: { c: [new Set([new Map([['k', new Date(2)]])])] } } }],
    ['typed-arrays', [new Float32Array([0.1, NaN]), new Uint8Array([1, 2]), new BigUint64Array([18446744073709551615n])]],
    ['nan-shared', { a: NaN, b: [NaN] }],
    ['string-root', 'just a string'],
    ['undefined-root', undefined],
  ];
}

if (mode === 'fixtures') {
  const out = [];
  for (const [name, value] of handpicked()) {
    out.push({ name, dedupe: false, text: SuperJSON.stringify(value) });
    out.push({ name: name + ' (dedupe)', dedupe: true, text: new SuperJSON({ dedupe: true }).stringify(value) });
  }
  const count = Number(process.argv[3] ?? 400);
  for (let i = 0; i < count; i++) {
    const random = rng(1000 + i);
    const value = generate(random, 4, []);
    const dedupe = i % 5 === 0;
    out.push({ name: `random ${i}`, dedupe, text: new SuperJSON({ dedupe }).stringify(value) });
  }
  process.stdout.write(JSON.stringify(out));
} else if (mode === 'roundtrip') {
  let input = '';
  process.stdin.setEncoding('utf8');
  process.stdin.on('data', (chunk) => (input += chunk));
  process.stdin.on('end', () => {
    const cases = JSON.parse(input);
    const out = cases.map(({ dedupe, text }) => {
      const sj = new SuperJSON({ dedupe });
      try {
        return sj.stringify(sj.parse(text));
      } catch (e) {
        return null;
      }
    });
    process.stdout.write(JSON.stringify(out));
  });
} else {
  console.error('usage: node compat.mjs fixtures|roundtrip');
  process.exit(2);
}
