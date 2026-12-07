// Builds the README banner: SVG sources and PNG exports, light and dark,
// English and Chinese.
//
//   node docs/assets/banner/build.mjs
//
// Needs Playwright with Chromium (require('playwright')). The layout runs in
// the browser so text is measured with the real fonts (Inter, and a CJK
// fallback for Chinese); the SVG is then written out and screenshotted.
// The README shows the PNGs, because an SVG in <img> falls back to whatever
// fonts the viewer has.

import { createRequire } from 'node:module';
import { execFileSync } from 'node:child_process';
import { readFileSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const require = createRequire(import.meta.url);
const { chromium } = require('playwright');

const here = dirname(fileURLToPath(import.meta.url));
const logoSrc = readFileSync(join(here, '../logo/myco-logo.svg'), 'utf8');

// Harnesses on the top row. Product names only, each with a neutral glyph;
// no vendor logos. The supported list is in README.md#supported-agents
// (19 CLI agents, plus claude.ai cloud sessions).
const HARNESSES = [
  { name: 'Claude Code', glyph: 'term' },
  { name: 'Codex', glyph: 'term' },
  { name: 'claude.ai', glyph: 'cloud' },
  { name: 'Gemini CLI', glyph: 'term' },
  { name: 'Cursor', glyph: 'term' },
  { name: 'OpenCode', glyph: 'term' },
  { more: { en: '+14 more', zh: '另有 14 个' } },
];

const DEVICES = [
  { icon: 'laptop', en: 'Laptop', zh: '笔记本' },
  { icon: 'desktop', en: 'Desktop', zh: '台式机' },
  { icon: 'server', en: 'Server', zh: '服务器' },
  { icon: 'phone', en: 'Phone', zh: '手机' },
  { icon: 'cloud', en: 'Cloud VM', zh: '云主机' },
];

const COPY = {
  en: {
    top: 'YOUR AGENTS',
    tagline: 'One network for all your agents and all your machines.',
    taglineLines: ['One network for all your agents', 'and all your machines.'],
  },
  zh: {
    top: '你的 AGENT',
    tagline: '一张网，连起你所有的 agent 和所有的设备。',
    taglineLines: ['一张网，连起你所有的 agent', '和所有的设备。'],
  },
};

const THEMES = {
  light: {
    bg: '#f3efe6',
    grid: '#0a0a0a',
    gridOpacity: 0.07,
    chip: '#fffdf8',
    chipStroke: '#ded7c8',
    text: '#141414',
    muted: '#6f6a5f',
    line: '#bdb4a2',
    accent: '#2f8a68',
    glow: '#3a9a78',
    glowOpacity: 0.16,
    hub: '#fffdf8',
    ink: '#0a0a0a',
    icon: '#141414',
  },
  dark: {
    bg: '#0b0b0c',
    grid: '#ffffff',
    gridOpacity: 0.07,
    chip: '#161618',
    chipStroke: '#2c2c30',
    text: '#f2f2f2',
    muted: '#8b8b92',
    line: '#45454b',
    accent: '#4cc293',
    glow: '#3a9a78',
    glowOpacity: 0.28,
    hub: '#121213',
    ink: '#fafafa',
    icon: '#e8e8ea',
  },
};

function layoutInPage({ W, H, lang, theme, compact, rounded, logoSrc, HARNESSES, DEVICES, COPY }) {
  const font = "Inter, 'Segoe UI', 'Helvetica Neue', Arial, sans-serif";
  const zhFont = "Inter, 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', 'Noto Sans SC', 'WenQuanYi Zen Hei', sans-serif";
  const ff = lang === 'zh' ? zhFont : font;
  const mono = "'JetBrains Mono', 'SF Mono', Menlo, Consolas, monospace";
  const t = theme;
  const copy = COPY[lang];

  const ctx = document.createElement('canvas').getContext('2d');
  const measure = (s, size, weight = 500, family = ff) => {
    ctx.font = `${weight} ${size}px ${family}`;
    return ctx.measureText(s).width;
  };
  const esc = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;');
  const out = [];
  const push = (s) => out.push(s);

  // Geometry. The wide layout (README on desktop, share image) puts every
  // chip on one row; the compact one (README on a phone) stacks them in two
  // rows inside a panel and makes the type bigger.
  const L = compact
    ? { yLabelTop: 46, chipRows: [[0, 1, 2], [3, 4, 5, 6]], chipY: 72, chipH: 52, rowGap: 14, chipFont: 22,
        hubCY: 340, hubH: 116, hubW: 360, logoH: 64, devCY: 536, devGap: 142, devR: 50, devLabelY: 618, devFont: 24,
        taglineY: [688, 728], taglineSize: 30, ring: [250, 112], glow: [300, 170] }
    : { yLabelTop: 52, chipRows: [[0, 1, 2, 3, 4, 5, 6]], chipY: 82, chipH: 50, rowGap: 0, chipFont: 20,
        hubCY: 300, hubH: 108, hubW: 330, logoH: 60, devCY: 470, devGap: 190, devR: 46, devLabelY: 538, devFont: 20,
        taglineY: [600], taglineSize: lang === 'zh' ? 28 : 27, ring: [236, 110], glow: [330, 190] };
  const { yLabelTop, chipH, hubCY, hubH, hubW, devCY, devLabelY } = L;

  push(`<svg xmlns="http://www.w3.org/2000/svg" width="${W}" height="${H}" viewBox="0 0 ${W} ${H}" role="img" aria-label="myco connects your AI agents (Claude Code, Codex, claude.ai, Gemini CLI, Cursor, OpenCode and more) with all your machines (laptop, desktop, server, phone, cloud)">`);
  push(`<defs>
<pattern id="dots" width="20" height="20" patternUnits="userSpaceOnUse"><circle cx="10" cy="10" r="1.3" fill="${t.grid}" fill-opacity="${t.gridOpacity}"/></pattern>
<radialGradient id="fade" cx="50%" cy="47%" r="62%"><stop offset="0" stop-color="#fff" stop-opacity="1"/><stop offset="0.7" stop-color="#fff" stop-opacity="0.55"/><stop offset="1" stop-color="#fff" stop-opacity="0"/></radialGradient>
<mask id="gridMask"><rect width="${W}" height="${H}" fill="url(#fade)"/></mask>
<radialGradient id="glow"><stop offset="0" stop-color="${t.glow}" stop-opacity="${t.glowOpacity}"/><stop offset="1" stop-color="${t.glow}" stop-opacity="0"/></radialGradient>
</defs>`);
  const rx = rounded ? 24 : 0;
  push(`<rect width="${W}" height="${H}" rx="${rx}" fill="${t.bg}"/>`);
  push(`<rect width="${W}" height="${H}" rx="${rx}" fill="url(#dots)" mask="url(#gridMask)"/>`);

  // Row labels.
  const eyebrow = (s, y) => {
    const size = 15;
    push(`<text x="${W / 2}" y="${y}" text-anchor="middle" font-family="${ff}" font-size="${size}" font-weight="600" letter-spacing="3" fill="${t.muted}">${esc(s)}</text>`);
  };
  eyebrow(copy.top, yLabelTop);

  // Top row: harness chips.
  const chipFont = L.chipFont, padX = compact ? 16 : 17, glyphW = 22, glyphGap = 8, gap = compact ? 12 : 12;
  const chips = HARNESSES.map((h) => {
    const label = h.more ? h.more[lang] : h.name;
    const tw = measure(label, chipFont, h.more ? 500 : 600);
    const w = Math.round(tw + padX * 2 + (h.more ? 0 : glyphW + glyphGap));
    return { ...h, label, tw, w };
  });
  L.chipRows.forEach((row, r) => {
    const rc = row.map((i) => chips[i]);
    const total = rc.reduce((a, c) => a + c.w, 0) + gap * (rc.length - 1);
    let x = (W - total) / 2;
    for (const c of rc) { c.x = x; c.cx = x + c.w / 2; c.y = L.chipY + r * (chipH + L.rowGap); x += c.w + gap; }
  });
  const chipsBottom = L.chipY + L.chipRows.length * chipH + (L.chipRows.length - 1) * L.rowGap;
  // Where the threads leave the agents: under each chip on one row; spread
  // along the bottom of the panel when the chips are stacked.
  const origins = L.chipRows.length === 1
    ? chips.map((c) => c.cx)
    : [0, 1, 2, 3, 4].map((i) => W / 2 + (i - 2) * 120);

  // Hub geometry.
  const hubX = W / 2 - hubW / 2, hubY = hubCY - hubH / 2;

  // Devices geometry.
  const devGap = L.devGap;
  const devXs = DEVICES.map((_, i) => W / 2 + (i - (DEVICES.length - 1) / 2) * devGap);
  const devTop = devCY - L.devR + 12;

  // Glow behind the hub, and rings of dots (the dot-matrix nod).
  push(`<ellipse cx="${W / 2}" cy="${hubCY}" rx="${L.glow[0]}" ry="${L.glow[1]}" fill="url(#glow)"/>`);
  for (const [rx, ry, n, op] of [[L.ring[0], L.ring[1], 64, 0.3]]) {
    let s = '';
    for (let i = 0; i < n; i++) {
      const a = (i / n) * Math.PI * 2;
      s += `<circle cx="${(W / 2 + rx * Math.cos(a)).toFixed(1)}" cy="${(hubCY + ry * Math.sin(a)).toFixed(1)}" r="1.8"/>`;
    }
    push(`<g fill="${t.accent}" fill-opacity="${op}">${s}</g>`);
  }

  // Threads: dotted curves from each chip into the hub, and from the hub
  // out to each device. Every other thread is in the accent colour.
  const thread = (d, accent) =>
    push(`<path d="${d}" fill="none" stroke="${accent ? t.accent : t.line}" stroke-width="3.2" stroke-linecap="round" stroke-dasharray="0 9"/>`);
  const packet = (px, py) =>
    push(`<circle cx="${px.toFixed(1)}" cy="${py.toFixed(1)}" r="5" fill="${t.accent}"/><circle cx="${px.toFixed(1)}" cy="${py.toFixed(1)}" r="10" fill="${t.accent}" fill-opacity="0.18"/>`);
  const bez = (p0, p1, p2, p3, s) => {
    const u = 1 - s;
    return [
      u * u * u * p0[0] + 3 * u * u * s * p1[0] + 3 * u * s * s * p2[0] + s * s * s * p3[0],
      u * u * u * p0[1] + 3 * u * u * s * p1[1] + 3 * u * s * s * p2[1] + s * s * s * p3[1],
    ];
  };
  const packets = [];
  origins.forEach((ox, i) => {
    const sx = ox, sy = chipsBottom + (compact ? 14 : 6);
    const ex = W / 2 + (ox - W / 2) * (compact ? 0.45 : 0.32), ey = hubY - 4;
    const p = [[sx, sy], [sx, sy + 70], [ex, ey - 70], [ex, ey]];
    thread(`M${sx.toFixed(1)} ${sy}C${sx.toFixed(1)} ${sy + 70} ${ex.toFixed(1)} ${ey - 70} ${ex.toFixed(1)} ${ey}`, i % 2 === 0);
    if (i === 1 || i === (compact ? 3 : 4)) packets.push(bez(...p, 0.45));
  });
  devXs.forEach((dx, i) => {
    const sx = W / 2 + (dx - W / 2) * 0.32, sy = hubY + hubH + 4;
    const ey = devTop - 12;
    const p = [[sx, sy], [sx, sy + 55], [dx, ey - 55], [dx, ey]];
    thread(`M${sx.toFixed(1)} ${sy}C${sx.toFixed(1)} ${sy + 55} ${dx.toFixed(1)} ${ey - 55} ${dx.toFixed(1)} ${ey}`, i % 2 === 1);
    if (i === 0 || i === 3) packets.push(bez(...p, 0.55));
  });
  packets.forEach(([px, py]) => packet(px, py));

  // Chips on top of the threads.
  if (compact) {
    push(`<rect x="24" y="${L.chipY - 14}" width="${W - 48}" height="${chipsBottom - L.chipY + 28}" rx="34" fill="${t.chip}" fill-opacity="0.45" stroke="${t.chipStroke}" stroke-width="1.5" stroke-dasharray="4 6"/>`);
  }
  for (const c of chips) {
    const chipY = c.y;
    const dashed = c.more ? ` stroke-dasharray="4 5"` : '';
    push(`<rect x="${c.x.toFixed(1)}" y="${chipY}" width="${c.w}" height="${chipH}" rx="${chipH / 2}" fill="${c.more ? t.bg : t.chip}" stroke="${t.chipStroke}" stroke-width="1.5"${dashed}/>`);
    let tx = c.x + padX;
    if (!c.more) {
      const gx = tx, gy = chipY + chipH / 2;
      if (c.glyph === 'term') {
        // A prompt: chevron and underscore.
        push(`<path d="M${gx + 2} ${gy - 7}l7 7-7 7M${gx + 12} ${gy + 7}h9" fill="none" stroke="${t.accent}" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round"/>`);
      } else {
        // A cloud outline: an agent that runs in the cloud.
        push(`<path transform="translate(${gx} ${gy})" d="M5 8h12a5 5 0 0 0 .5-9.97A6.5 6.5 0 0 0 5.2-2.6 5.3 5.3 0 0 0 5 8z" fill="none" stroke="${t.accent}" stroke-width="2.4" stroke-linejoin="round"/>`);
      }
      tx += glyphW + glyphGap;
    }
    push(`<text x="${tx.toFixed(1)}" y="${chipY + chipH / 2 + chipFont * 0.35}" font-family="${ff}" font-size="${chipFont}" font-weight="${c.more ? 500 : 600}" fill="${c.more ? t.muted : t.text}">${esc(c.label)}</text>`);
  }

  // The hub: the real myco logo (mushroom and wordmark) in a pill.
  push(`<rect x="${hubX}" y="${hubY}" width="${hubW}" height="${hubH}" rx="${hubH / 2}" fill="${t.hub}" stroke="${t.accent}" stroke-width="2.5"/>`);
  const logoH = L.logoH, logoW = logoH * (869.6 / 229.2);
  const logo = logoSrc
    .replace('<svg ', `<svg x="${(W / 2 - logoW / 2).toFixed(1)}" y="${(hubCY - logoH / 2).toFixed(1)}" width="${logoW.toFixed(1)}" height="${logoH}" `)
    .replace(/id="m"/g, 'id="logo-cut"')
    .replace(/url\(#m\)/g, 'url(#logo-cut)')
    .replace(/fill="#0a0a0a"/g, `fill="${t.ink}"`);
  push(logo);

  // Bottom row: devices as line icons.
  const s = `fill="none" stroke="${t.icon}" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round"`;
  const icons = {
    laptop: (cx, cy) => `<rect x="${cx - 24}" y="${cy - 20}" width="48" height="31" rx="3" ${s}/><path d="M${cx - 32} ${cy + 18}h64l-4 6h-56z" ${s}/>`,
    desktop: (cx, cy) => `<rect x="${cx - 28}" y="${cy - 24}" width="56" height="38" rx="3" ${s}/><path d="M${cx - 6} ${cy + 14}l-3 10M${cx + 6} ${cy + 14}l3 10M${cx - 14} ${cy + 25}h28" ${s}/>`,
    server: (cx, cy) => `<rect x="${cx - 26}" y="${cy - 24}" width="52" height="21" rx="3" ${s}/><rect x="${cx - 26}" y="${cy + 3}" width="52" height="21" rx="3" ${s}/><path d="M${cx - 16} ${cy - 13.5}h0M${cx - 8} ${cy - 13.5}h0M${cx - 16} ${cy + 13.5}h0M${cx - 8} ${cy + 13.5}h0" stroke="${t.accent}" stroke-width="4.5" stroke-linecap="round"/><path d="M${cx + 6} ${cy - 13.5}h12M${cx + 6} ${cy + 13.5}h12" ${s}/>`,
    phone: (cx, cy) => `<rect x="${cx - 16}" y="${cy - 28}" width="32" height="56" rx="7" ${s}/><path d="M${cx - 5} ${cy - 21}h10" ${s}/><circle cx="${cx}" cy="${cy + 20}" r="1.6" fill="${t.icon}"/>`,
    cloud: (cx, cy) => `<path d="M${cx - 18} ${cy + 18}h36a12 12 0 0 0 1-23.95A17 17 0 0 0 ${cx - 13} ${cy - 10}a14 14 0 0 0 -5 28z" ${s}/><path d="M${cx - 6} ${cy + 6}h12" stroke="${t.accent}" stroke-width="2.6" stroke-linecap="round"/>`,
  };
  DEVICES.forEach((d, i) => {
    const cx = devXs[i];
    push(`<circle cx="${cx}" cy="${devCY}" r="${L.devR}" fill="${t.chip}" stroke="${t.chipStroke}" stroke-width="1.5"/>`);
    push(icons[d.icon](cx, devCY));
    push(`<text x="${cx}" y="${devLabelY}" text-anchor="middle" font-family="${ff}" font-size="${L.devFont}" font-weight="600" fill="${t.text}">${esc(d[lang])}</text>`);
  });

  // Tagline.
  const lines = compact ? copy.taglineLines : [copy.tagline];
  lines.forEach((ln, i) =>
    push(`<text x="${W / 2}" y="${L.taglineY[i]}" text-anchor="middle" font-family="${ff}" font-size="${L.taglineSize}" font-weight="600" fill="${t.text}">${esc(ln)}</text>`));

  push('</svg>');
  return out.join('\n');
}

const shells = (svg) => `<!doctype html><meta charset="utf-8"><style>html,body{margin:0;background:transparent}svg{display:block}</style><body>${svg}</body>`;
const SIZES = { wide: [1280, 640, 2], compact: [760, 780, 1.5] };
const pngs = [];

const browser = await chromium.launch();
try {
  for (const lang of ['en', 'zh']) for (const theme of ['light', 'dark']) for (const form of ['wide', 'compact', 'share']) {
    if (form === 'share' && theme !== 'dark') continue;
    const [W, H, scale] = SIZES[form === 'share' ? 'wide' : form];
    const page = await browser.newPage({ viewport: { width: W, height: H }, deviceScaleFactor: form === 'share' ? 1 : scale });
    await page.setContent(shells(''));
    await page.evaluate(() => document.fonts.ready);
    const svg = await page.evaluate(layoutInPage, {
      W, H, lang, theme: THEMES[theme], compact: form === 'compact', rounded: form !== 'share',
      logoSrc, HARNESSES, DEVICES, COPY,
    });
    const z = lang === 'zh' ? '.zh' : '';
    const base = form === 'share' ? `share${z}` : `banner-${theme}${form === 'compact' ? '-compact' : ''}${z}`;
    if (form !== 'share') writeFileSync(join(here, `${base}.svg`), svg + '\n');
    await page.setContent(shells(svg));
    await page.evaluate(() => document.fonts.ready);
    await page.locator('svg').first().screenshot({ path: join(here, `${base}.png`), omitBackground: true });
    pngs.push(join(here, `${base}.png`));
    await page.close();
    console.log('wrote', base);
  }
} finally {
  await browser.close();
}

// Shrink the PNGs: flat colours quantize to a small palette with no visible loss.
execFileSync('python3', ['-c', `
import sys
from PIL import Image
for p in sys.argv[1:]:
    im = Image.open(p).convert('RGBA')
    im.quantize(colors=128, method=Image.Quantize.FASTOCTREE, dither=Image.Dither.NONE).save(p, optimize=True)
`, ...pngs]);
