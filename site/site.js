// The page reads without this file: it only adds the first-screen film, the three-question tabs and the language choice.
(() => {
  const root = document.documentElement, $ = s => document.querySelector(s), $$ = s => [...document.querySelectorAll(s)];
  const moving = root.classList.contains('film');
  const seen = (el, threshold, then) => new IntersectionObserver((es, io) => {
    if (es.some(e => e.isIntersecting)) { io.disconnect(); then(); }
  }, {threshold}).observe(el);

  // three questions
  const tabs = $$('.qs [role=tab]'), panels = tabs.map(t => document.getElementById(t.getAttribute('aria-controls')));
  const select = n => tabs.forEach((t, i) => {
    t.setAttribute('aria-selected', i === n);
    t.tabIndex = i === n ? 0 : -1;
    panels[i].classList.toggle('on', i === n);
  });
  panels.forEach((p, i) => { p.setAttribute('role', 'tabpanel'); p.setAttribute('aria-labelledby', tabs[i].id); p.tabIndex = 0; });
  tabs.forEach((t, i) => {
    t.addEventListener('click', () => select(i));
    t.addEventListener('keydown', e => {
      const to = {ArrowRight: i + 1, ArrowDown: i + 1, ArrowLeft: i - 1, ArrowUp: i - 1, Home: 0, End: tabs.length - 1}[e.key];
      if (to === undefined) return;
      e.preventDefault();
      const n = (to + tabs.length) % tabs.length;
      select(n);
      tabs[n].focus();
    });
  });
  select(0);
  const go = $('#go'), said = $('#said');
  go.addEventListener('click', () => {
    const on = go.getAttribute('aria-pressed') !== 'true';
    go.setAttribute('aria-pressed', on);
    said.textContent = on ? said.dataset.yes : said.dataset.no;
  });

  // the language menu opens without this file; this adds the remembered choice and the ways to close it
  const menu = $('#lang');
  const remember = a => { try { localStorage.setItem('visum.site.lang', a.hreflang); } catch { /* storage may be blocked */ } };
  menu.querySelectorAll('a').forEach(a => {
    a.addEventListener('auxclick', () => remember(a));
    a.addEventListener('click', e => {
      remember(a);
      if (a.getAttribute('aria-current')) { e.preventDefault(); menu.open = false; }
      else a.hash = location.hash;
    });
  });
  addEventListener('click', e => { if (!menu.contains(e.target)) menu.open = false; });
  menu.addEventListener('focusout', e => { if (e.relatedTarget && !menu.contains(e.relatedTarget)) menu.open = false; });
  addEventListener('keydown', e => {
    if (e.key !== 'Escape' || !menu.open) return;
    menu.open = false;
    menu.querySelector('summary').focus();
  });

  // the first screen: one thread, three rings. `draw(t)` paints second t of the film; its last second is the still picture.
  const END = 17.4, scene = $('#scene'), canvas = $('#thread'), x = canvas.getContext('2d'), rings = $$('#scene .ring');
  const TAU = Math.PI * 2, clamp = v => Math.max(0, Math.min(1, v)), part = (t, from, length) => clamp((t - from) / length);
  const soft = v => v * v * (3 - 2 * v), out = v => 1 - (1 - v) ** 3, mix = (a, b, v) => a + (b - a) * v;
  const AGENT = [140, 134, 255], GOLD = [222, 168, 78], IVORY = [244, 236, 214], RED = [255, 120, 90];
  const rgb = (c, a) => `rgba(${c[0] | 0},${c[1] | 0},${c[2] | 0},${a})`, blend = (a, b, v) => a.map((q, i) => mix(q, b[i], v));
  let seed = 5;
  const random = () => (seed = seed * 16807 % 2147483647) / 2147483647;
  const strands = Array.from({length: 34}, () => ({y: random() * 2 - 1, p: random() * 7, q: random() * 7, w: .5 + random() * .7, a: .1 + random() * .26, c: random() < .6 ? IVORY : GOLD, s: random(), v: .03 + random() * .04}));
  strands.sort((a, b) => a.y - b.y).forEach((b, i) => { b.u = -1 + 2 * i / 33; b.k = Math.sin(i * 2.4); });

  let W, H, C, R, K, tall, few, path, start, length;    // geometry, read from the page; `tall` when the rings are stacked
  const at = (u, v) => tall ? [C[0][0] - v * R, u] : [u, C[0][1] + v * R];        // along the rings, across them
  const along = i => C[i][tall ? 1 : 0];
  const measure = () => {
    const box = scene.getBoundingClientRect();
    W = box.width; H = box.height;
    C = rings.map(r => { const b = r.getBoundingClientRect(); return [b.left - box.left + b.width / 2, b.top - box.top + b.height / 2]; });
    R = rings[0].offsetWidth / 2; K = R / 118; tall = C[1][1] - C[0][1] > R;
    const dpr = Math.min(devicePixelRatio || 1, tall ? 1.5 : 2, Math.sqrt(3e6 / (W * H)));
    canvas.width = W * dpr; canvas.height = H * dpr;
    x.setTransform(dpr, 0, 0, dpr, 0, 0);
    few = strands.filter((b, i) => !tall || i % 2);
    start = tall ? -20 : -40; length = (tall ? H : W) + 60;
    const near = (i, a, v) => at(along(i) + a * R, v);                             // close to ring i, in radii
    const far = (f, v) => { const i = f < 1 ? 0 : 1; return at(mix(along(i), along(i + 1), f - i), v); };
    const from = (f, v) => at(mix(start, along(0) - R, f), v);
    const inV = (a, v) => [C[2][0] + a * R, C[2][1] + v * R];
    const V = [[-.356, -.305], [-.068, .407], [0, .542], [.068, .407], [.356, -.305]].map(p => inV(...p));
    const points = [from(0, .68), from(.4, .46), from(.71, .15), near(0, -1.017, 0), near(0, 0, 0), near(0, 1, .085),
      far(.469, .46), far(.6135, 1), far(.783, 1.41), far(.952, 1.49), near(1, .305, 1.254), near(1, .203, .73), near(1, .017, .32), near(1, .153, .017),
      near(1, .763, -.186), far(1.411, -.22), far(1.568, -.1), near(2, -1.017, 0),
      ...tall
        ? [inV(-.16, -.74), inV(-.36, -.48), inV(-.4, -.385), ...V, inV(.4, -.385), inV(.47, -.35), inV(.67, .02), inV(.46, .74), inV(.1, 1.45), [C[2][0], H + 40]]
        : [inV(-.627, -.203), inV(-.475, -.339), inV(-.407, -.373), ...V, inV(.407, -.373), inV(.475, -.339), inV(.644, -.203), inV(1.017, -.05), [mix(C[2][0] + R, W, .4), C[2][1] - .24 * R], [W + 40, C[2][1] - .63 * R]]];
    path = [];
    for (let i = 0; i < points.length - 1; i++) {
      const p = [points[Math.max(0, i - 1)], points[i], points[i + 1], points[Math.min(points.length - 1, i + 2)]];
      for (let j = 0; j < 40; j++) {
        const u = j / 40;
        path.push([0, 1].map(d => .5 * (2 * p[1][d] + (p[2][d] - p[0][d]) * u + (2 * p[0][d] - 5 * p[1][d] + 4 * p[2][d] - p[3][d]) * u * u + (3 * p[1][d] - p[0][d] - 3 * p[2][d] + p[3][d]) * u * u * u)));
      }
    }
    path.push(points[points.length - 1]);
    strands.forEach(b => {
      b.g = axis(start, along(2));
      b.g.addColorStop(0, rgb(b.c, b.a * .25)); b.g.addColorStop(.2, rgb(b.c, b.a)); b.g.addColorStop(.9, rgb(b.c, b.a * .8)); b.g.addColorStop(1, rgb(b.c, 0));
    });
  };
  const M = i => i * 40;
  // where the agent's light is: [second, place on the path, pace]
  const KEYS = [[.6, 0], [1.9, M(3) - 4, out], [3.6, M(3) - 4], [4.5, M(5)], [5.6, M(9)], [6.05, M(9) + 6], [6.9, M(13)], [7.7, M(14) + 10, out], [8.8, M(15) + 6, out], [9.35, M(17) - 2, v => v * v], [9.75, M(16)], [13.6, M(16) + 4], [14.2, M(17) + 6], [15.7, M(28)], [16.6, M(31)]];
  const place = t => {
    for (let i = 1; i < KEYS.length; i++) if (t <= KEYS[i][0]) return mix(KEYS[i - 1][1], KEYS[i][1], (KEYS[i][2] || soft)(clamp((t - KEYS[i - 1][0]) / (KEYS[i][0] - KEYS[i - 1][0]))));
    return M(31);
  };
  const point = p => { const j = Math.min(path.length - 1, Math.floor(p)), n = Math.min(path.length - 1, j + 1); return [mix(path[j][0], path[n][0], p - j), mix(path[j][1], path[n][1], p - j)]; };
  const trace = (from, to) => { x.beginPath(); x.moveTo(...path[from]); for (let j = from + 4; j < to; j += 4) x.lineTo(...path[j]); x.lineTo(...path[to]); };
  const halos = new Map();
  const halo = c => {                                                              // one small picture per colour
    const name = c.map(v => v >> 3).join();
    if (!halos.has(name)) {
      const s = document.createElement('canvas'), y = s.getContext('2d'), g = y.createRadialGradient(64, 64, 0, 64, 64, 64);
      s.width = s.height = 128;
      g.addColorStop(0, rgb(c, 1)); g.addColorStop(.35, rgb(c, .38)); g.addColorStop(1, rgb(c, 0));
      y.fillStyle = g; y.fillRect(0, 0, 128, 128);
      halos.set(name, s);
    }
    return halos.get(name);
  };
  const glow = (px, py, r, c, a) => { x.globalAlpha = Math.max(0, Math.min(1, a)); x.drawImage(halo(c), px - r, py - r, r * 2, r * 2); x.globalAlpha = 1; };
  const light = paint => { x.save(); x.globalCompositeOperation = 'lighter'; paint(); x.restore(); };
  const image = new Image();
  image.src = scene.dataset.ring;
  const ring = (i, a, front) => {
    const s = R * 2.5;
    x.save();
    if (front) { x.beginPath(); tall ? x.rect(C[i][0] - R * 1.3, C[i][1] + R * .35, R * 2.6, R * 1.2) : x.rect(C[i][0] + R * .35, C[i][1] - R * 1.3, R * 1.2, R * 2.6); x.clip(); }
    x.globalAlpha = a; x.drawImage(image, C[i][0] - s / 2, C[i][1] - s / 2, s, s);
    x.restore();
  };
  const strandAt = (b, u, t) => {
    const c0 = along(0), gap = u < along(1) ? along(1) - c0 : along(2) - along(1), c = u < along(1) ? c0 : along(1), d = (u - c0) / K;
    const wave = (Math.sin(d * .011 + b.p + t * .35) * 6 + Math.sin(d * .02 + b.q - t * .28) * 3) / 118;
    if (u < c0) return (b.u * mix(26, 235, soft(clamp(-d / 360))) / 118 + wave * mix(.45, 1.5, clamp(-d / 300)));
    const turn = (u - c) / gap * Math.PI, side = u < along(1) ? 1 : -1;
    return (b.u * 26 * Math.cos(turn) * side + b.k * 22 * Math.sin(turn) ** 2) / 118 + wave * (.45 + .5 * Math.sin(turn) ** 2);
  };
  const axis = (a, b) => x.createLinearGradient(...(tall ? [0, a, 0, b] : [a, 0, b, 0]));

  const draw = t => {
    x.clearRect(0, 0, W, H);
    const lit = [part(t, 2.2, .7), part(t, 5.5, .5), part(t, 9.1, .35)].map(soft), here = i => soft(part(t, .1 + i * .18, .9)), turn = tall ? Math.PI / 2 : 0;
    const pulse = (from, len) => Math.sin(Math.PI * part(t, from, len)), in_ = part(t, .2, 2.2), reach = mix(start, along(2), in_ < .5 ? 4 * in_ ** 3 : 1 - (2 - 2 * in_) ** 3 / 2);
    // your messages: fine strands that gather into Visum
    light(() => few.forEach(b => {
      x.beginPath();
      for (let u = start; u <= reach; u += 12) x[u === start ? 'moveTo' : 'lineTo'](...at(u, strandAt(b, u, t)));
      x.strokeStyle = b.g; x.lineWidth = b.w; x.stroke();
      const u = start + (b.s + t * b.v) % 1 * (along(0) - start);
      if (u < reach && b.s < .6) glow(...at(u, strandAt(b, u, t)), 6, IVORY, .55);
    }));
    light(() => C.forEach((c, i) => glow(...c, R * 2, GOLD, (.05 + .13 * lit[i] + [.12 * pulse(2.2, 1.5), .16 * pulse(5.4, 1.6), .22 * soft(part(t, 14.5, .8))][i]) * here(i))));
    C.forEach((c, i) => ring(i, here(i) * (.42 + .58 * lit[i])));
    // the third ring closes: it waits for you
    const shut = soft(part(t, 8.75, .6)) * (1 - soft(part(t, 13.7, .6)));
    if (shut > .01) {
      const r = R * .9, k = mix(1, .1, soft(shut)), d = Math.acos(k) * 2, [cx, cy] = C[2];
      x.save(); x.beginPath(); x.arc(cx, cy, r, 0, 7); x.clip(); x.fillStyle = `rgba(11,12,14,${.72 * shut})`; x.fill();
      x.globalCompositeOperation = 'lighter'; x.lineWidth = .9; x.strokeStyle = rgb(GOLD, .5 * shut);
      for (let j = 0; j < 64; j++) { const a = j / 64 * TAU + shut * .5; x.beginPath(); x.moveTo(cx + r * Math.cos(a), cy + r * Math.sin(a)); x.lineTo(cx + r * Math.cos(a + d), cy + r * Math.sin(a + d)); x.stroke(); }
      x.restore();
    }
    // the agent's thread
    const p = place(t), n = Math.floor(p), gold = soft(part(t, 14.6, 1.6)), [hx, hy] = point(p);
    if (n > 2) {
      const g = axis(start, length), c0 = blend(AGENT, GOLD, gold), c1 = blend(blend(AGENT, IVORY, .35 * part(t, 3.4, 1.2)), GOLD, gold), c2 = blend(blend(AGENT, IVORY, .6 * part(t, 6.2, 1.2)), GOLD, gold);
      g.addColorStop(0, rgb(c0, 0)); g.addColorStop(.06, rgb(c0, .95)); g.addColorStop(.3, rgb(c1, 1)); g.addColorStop(.55, rgb(c2, 1)); g.addColorStop(1, rgb(gold ? GOLD : c2, 1));
      x.save(); x.lineJoin = x.lineCap = 'round'; x.strokeStyle = g;
      const fine = Math.max(.62, K);
      trace(0, n);
      x.globalCompositeOperation = 'lighter';
      x.globalAlpha = .07 + .04 * gold; x.lineWidth = 15 * fine; x.stroke();
      x.globalAlpha = .13 + .05 * gold; x.lineWidth = 7 * fine; x.stroke();
      x.globalCompositeOperation = 'source-over';
      x.globalAlpha = 1; x.lineWidth = (2.2 + .5 * gold) * Math.max(.8, K); x.stroke();
      if (n > M(19)) { trace(M(19), Math.min(n, M(27))); x.strokeStyle = rgb([238, 200, 118], 1); x.lineWidth = 5.5 * fine; x.shadowColor = 'rgba(232,180,90,.9)'; x.shadowBlur = 26 * fine; x.stroke(); }
      x.restore();
    }
    // the first ring answers
    const says = pulse(2.35, 1.5);
    if (says > 0) light(() => {
      x.strokeStyle = rgb(GOLD, .8 * says); x.lineWidth = 1.1;
      for (let j = -3; j <= 3; j++) {
        const a = Math.PI + turn + j * .26, s = [C[0][0] + R * Math.cos(a), C[0][1] + R * Math.sin(a)], m = tall ? [(s[0] + hx) / 2 + j * 5 * K, s[1] - 22 * K] : [s[0] - 22 * K, (s[1] + hy) / 2 + j * 5 * K];
        x.beginPath(); x.moveTo(...s); x.quadraticCurveTo(...m, hx, hy); x.stroke();
      }
    });
    // a message comes in, and the second ring reaches for the agent that forgot to ask
    const mail = part(t, 4.55, .75);
    if (mail > 0 && mail < 1) light(() => {
      const d = mix(2.42, 1, mail * mail) * R, l = d + (60 * mail + 10) * K, to = q => tall ? [C[1][0] + q, C[1][1]] : [C[1][0], C[1][1] - q];
      x.strokeStyle = rgb(IVORY, .5); x.lineWidth = 1.4; x.beginPath(); x.moveTo(...to(l)); x.lineTo(...to(d)); x.stroke();
      glow(...to(d), 22 * Math.max(.6, K), IVORY, .8);
    });
    const hand = soft(part(t, 5.15, .65)), gone = 1 - soft(part(t, 6.5, .6));
    if (hand > 0 && gone > 0) light(() => {
      x.strokeStyle = rgb(GOLD, .85 * gone);
      for (let j = 0; j < 5; j++) {
        const a = 1.15 + turn + j * .17, s = [C[1][0] + R * Math.cos(a), C[1][1] + R * Math.sin(a)], e = [mix(s[0], hx, hand), mix(s[1], hy, hand)], sway = (j - 2) * 9 * K * Math.sin(t * 3 + j), sag = 14 * K * hand;
        x.lineWidth = j === 2 ? 2 : 1.1; x.beginPath(); x.moveTo(...s); x.quadraticCurveTo((s[0] + e[0]) / 2 + (tall ? -sag : sway), (s[1] + e[1]) / 2 + (tall ? sway : sag), ...e); x.stroke();
      }
    });
    C.forEach((c, i) => { if (n > M([4, 14, 28][i]) - 30) ring(i, here(i) * (.42 + .58 * lit[i]), true); });
    if (t > .6) light(() => { const a = 1 - part(t, 16.4, .3), k = Math.max(.6, K); glow(hx, hy, 34 * k, gold ? GOLD : blend(AGENT, IVORY, .35), .75 * a); glow(hx, hy, 9 * k, [255, 255, 255], a); });
    const knock = part(t, 9.33, .9);
    if (knock > 0 && knock < 1) light(() => {
      const [cx, cy] = C[2];
      x.strokeStyle = rgb(RED, .8 * (1 - knock)); x.lineWidth = 2.4 * (1 - knock) + .4;
      x.beginPath(); x.arc(cx, cy, R * (1 + .16 * out(knock)), Math.PI * .72 + turn, Math.PI * 1.28 + turn); x.stroke();
      glow(...(tall ? [cx, cy - R] : [cx - R, cy]), (60 * (1 - knock) + 10) * K, RED, .45 * (1 - knock));
    });
  };

  const button = $('#film'), lines = $$('#scene [data-at]');
  const GATE = 8.1;                                                                // the film waits here until the third ring is in view
  let now = END, last = 0, playing = false, visible = true, reached = false;
  const settle = () => { playing = false; now = END; root.classList.remove('rolling'); root.classList.add('done'); button.textContent = button.dataset.again; draw(END); };
  const tick = time => {
    if (!playing) return;
    const before = now;
    if (visible) now += Math.min(.1, (time - last) / 1000);
    if (!reached && now > GATE) now = Math.max(before, GATE);
    last = time;
    if (now >= END) return settle();
    lines.forEach(l => l.classList.toggle('on', now >= l.dataset.at));
    if (visible && now !== before) draw(now);
    requestAnimationFrame(tick);
  };
  const roll = () => {
    now = 0; playing = true; last = performance.now();
    lines.forEach(l => l.classList.remove('on'));
    root.classList.remove('done');
    root.classList.add('rolling');
    button.hidden = false;
    button.textContent = button.dataset.skip;
    requestAnimationFrame(tick);
  };
  image.decode().then(() => {
    measure();
    root.classList.add('drawn');
    new ResizeObserver(() => { measure(); draw(now); }).observe(scene);
    if (!moving) return draw(END);
    button.addEventListener('click', () => playing ? settle() : roll());
    new IntersectionObserver(es => { reached = es[es.length - 1].isIntersecting; }, {threshold: .6}).observe(rings[2]);
    new IntersectionObserver(es => { visible = es[es.length - 1].isIntersecting; }, {threshold: .05}).observe(scene);
    roll();
  }, () => root.classList.add('done'));
  // copy buttons on install blocks
  $$('.copy-btn').forEach(b => {
    const label = b.textContent;
    let timer;
    b.addEventListener('click', () => {
      const target = document.getElementById(b.dataset.copy);
      if (!target) return;
      const text = target.textContent.trim();
      const done = () => {
        b.textContent = b.dataset.copied;
        b.classList.add('ok');
        clearTimeout(timer);
        timer = setTimeout(() => { b.textContent = label; b.classList.remove('ok'); }, 1800);
      };
      const fallback = () => {
        const ta = document.createElement('textarea');
        ta.value = text;
        ta.style.position = 'fixed';
        ta.style.opacity = '0';
        document.body.appendChild(ta);
        ta.select();
        try { if (document.execCommand('copy')) done(); } finally { ta.remove(); }
      };
      if (navigator.clipboard && navigator.clipboard.writeText) {
        navigator.clipboard.writeText(text).then(done, fallback);
      } else fallback();
    });
  });

  if (moving) $$('.fates li,.checks li').forEach(c => seen(c, .4, () => c.classList.add('in')));
})();
