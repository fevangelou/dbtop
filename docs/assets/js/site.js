/* dbtop site: tabs, copy buttons, live Braille ticker, syntax colours */
(() => {
    'use strict';

    const reduceMotion = window.matchMedia('(prefers-reduced-motion: reduce)').matches;

    /* ---------- Copy to clipboard ---------- */
    document.addEventListener('click', (e) => {
        const btn = e.target.closest('.copy');
        if (!btn) return;
        const source = document.getElementById(btn.dataset.copy);
        if (!source || !navigator.clipboard) return;
        navigator.clipboard.writeText(source.textContent.trim()).then(() => {
            const label = btn.querySelector('span');
            btn.dataset.done = '';
            label.textContent = 'Copied';
            setTimeout(() => {
                delete btn.dataset.done;
                label.textContent = 'Copy';
            }, 1800);
        });
    });

    /* ---------- Lightbox: links outside a gallery that open it (SuperModal.js) ---------- */
    document.addEventListener('click', (e) => {
        const link = e.target.closest('a[data-zoom-gallery]');
        if (!link || !window.SuperModal || e.ctrlKey || e.metaKey || e.shiftKey) return;
        const items = [...document.querySelectorAll(`a[data-supermodal="${link.dataset.zoomGallery}"]`)];
        const index = items.findIndex((a) => a.href === link.href);
        if (!items.length) return;
        e.preventDefault();
        window.SuperModal.open(items, Math.max(0, index));
    });

    /* ---------- Logo links: back to the very top, without "#top" (or an earlier anchor) in the address bar ---------- */
    document.querySelectorAll('a[href="#top"]').forEach((a) => {
        a.addEventListener('click', (e) => {
            e.preventDefault();
            window.scrollTo({ top: 0, behavior: reduceMotion ? 'auto' : 'smooth' });
            if (location.hash && history.replaceState) history.replaceState(null, '', location.pathname + location.search);
        });
    });

    /* ---------- Tabs (WAI-ARIA tabs pattern) ---------- */
    const select = (tabs, tab, focus) => {
        tabs.forEach((t) => {
            const on = t === tab;
            t.setAttribute('aria-selected', on ? 'true' : 'false');
            t.tabIndex = on ? 0 : -1;
            const panel = document.getElementById(t.getAttribute('aria-controls'));
            if (panel) panel.hidden = !on;
        });
        if (focus) tab.focus();
    };

    document.querySelectorAll('[role="tablist"]').forEach((list) => {
        const tabs = [...list.querySelectorAll('[role="tab"]')];
        list.addEventListener('click', (e) => {
            const tab = e.target.closest('[role="tab"]');
            if (tab) select(tabs, tab, false);
        });
        list.addEventListener('keydown', (e) => {
            const i = tabs.indexOf(document.activeElement);
            if (i < 0) return;
            let next = null;
            if (e.key === 'ArrowRight' || e.key === 'ArrowDown') next = tabs[(i + 1) % tabs.length];
            else if (e.key === 'ArrowLeft' || e.key === 'ArrowUp') next = tabs[(i - 1 + tabs.length) % tabs.length];
            else if (e.key === 'Home') next = tabs[0];
            else if (e.key === 'End') next = tabs[tabs.length - 1];
            else if (list.classList.contains('map') && /^[1-9]$/.test(e.key) && tabs[+e.key - 1]) next = tabs[+e.key - 1];
            if (next) {
                e.preventDefault();
                select(tabs, next, true);
            }
        });
    });

    /* ---------- Links that also open a tab in the section they point to ---------- */
    document.querySelectorAll('a[data-select-tab]').forEach((a) => a.addEventListener('click', () => {
        const tab = document.getElementById(a.dataset.selectTab);
        if (tab) tab.click();
    }));

    /* ---------- Install: distro tiles select their package-manager tab ---------- */
    const repoTabs = document.getElementById('repo-tabs');
    if (repoTabs) {
        const tiles = [...document.querySelectorAll('.distro[data-tab]')];
        const sync = () => {
            const cur = repoTabs.querySelector('[role="tab"][aria-selected="true"]');
            tiles.forEach((t) => {
                if (cur && t.dataset.tab === cur.id) t.setAttribute('aria-current', 'true');
                else t.removeAttribute('aria-current');
            });
        };
        tiles.forEach((t) => t.addEventListener('click', () => {
            const tab = document.getElementById(t.dataset.tab);
            if (!tab) return;
            tab.click();
            sync();
            repoTabs.scrollIntoView({ behavior: reduceMotion ? 'auto' : 'smooth', block: 'nearest' });
        }));
        // keep the tiles in step when the tabs are used directly (click or arrow keys)
        repoTabs.addEventListener('click', () => setTimeout(sync));
        repoTabs.addEventListener('keydown', () => setTimeout(sync));
        sync();
    }

    /* ---------- Screencasts: loop while in view, play/pause, chapters ---------- */
    document.querySelectorAll('[data-cast]').forEach((cast) => {
        const video = cast.querySelector('video');
        const toggle = cast.querySelector('.cast-toggle');
        const bar = cast.querySelector('.cast-progress span');
        const steps = [...cast.querySelectorAll('.chapters button')];
        const time = cast.querySelector('.cast-time');
        const fmt = (x) => Math.floor(x / 60) + ':' + String(Math.floor(x % 60)).padStart(2, '0');
        if (!video || !toggle) return;

        // our own controls replace the native ones (kept in the HTML for no-JS visitors)
        video.removeAttribute('controls');
        toggle.hidden = false;
        const name = (video.getAttribute('aria-label') || 'screencast').replace(/^Screencast: /, '');
        let userPaused = reduceMotion; // never start moving on its own under reduced motion
        let raf = 0;

        const play = () => {
            const p = video.play();
            if (p && p.catch) p.catch(() => {});
        };

        const setUI = () => {
            const playing = !video.paused;
            toggle.querySelector('use').setAttribute('href', 'assets/img/icons.svg#i-' + (playing ? 'pause' : 'play'));
            toggle.querySelector('span').textContent = playing ? 'Pause' : 'Play';
            toggle.setAttribute('aria-label', (playing ? 'Pause' : 'Play') + ' the screencast: ' + name);
        };

        const tick = () => {
            const t = video.currentTime;
            if (bar && video.duration) bar.style.transform = 'scaleX(' + Math.min(1, t / video.duration) + ')';
            if (time && video.duration) time.textContent = fmt(t) + ' / ' + fmt(video.duration);
            let cur = -1;
            steps.forEach((b, i) => {
                if (t + 0.01 >= parseFloat(b.dataset.t)) cur = i;
            });
            steps.forEach((b, i) => {
                if (i === cur) b.setAttribute('aria-current', 'step');
                else b.removeAttribute('aria-current');
            });
            if (!video.paused) raf = requestAnimationFrame(tick);
        };

        video.addEventListener('play', () => {
            setUI();
            cancelAnimationFrame(raf);
            raf = requestAnimationFrame(tick);
        });
        video.addEventListener('pause', () => {
            setUI();
            tick();
        });
        video.addEventListener('seeked', tick);

        toggle.addEventListener('click', () => {
            if (video.paused) {
                userPaused = false;
                play();
            } else {
                userPaused = true;
                video.pause();
            }
        });
        video.addEventListener('click', () => toggle.click());

        steps.forEach((b) => b.addEventListener('click', () => {
            video.currentTime = parseFloat(b.dataset.t) + 0.05;
            userPaused = false;
            play();
        }));

        // loop only while on screen; a pause from the visitor sticks
        if ('IntersectionObserver' in window) {
            new IntersectionObserver((entries) => {
                if (entries[0].isIntersecting) {
                    if (!userPaused) play();
                } else if (!video.paused) {
                    video.pause();
                }
            }, { threshold: 0.35 }).observe(video);
        } else if (!userPaused) {
            play();
        }
        setUI();
    });

    /* ---------- Syntax colours for bash / ini blocks ---------- */
    const esc = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
    const span = (cls, s) => `<span class="${cls}">${esc(s)}</span>`;

    const bashLine = (line) => {
        if (/^\s*#/.test(line)) return span('t-c', line);
        // a trailing "# comment" after a command
        const hash = line.search(/\s#/);
        if (hash > 0) return bashLine(line.slice(0, hash)) + span('t-c', line.slice(hash));
        let first = true;
        return line.split(/(\s+)/).map((tok) => {
            if (/^\s+$/.test(tok) || tok === '') return tok;
            if (tok === '&&' || tok === '|' || /^<<'?\w+'?$/.test(tok)) { first = tok !== '|' && tok !== '&&' ? first : true; return span('t-op', tok); }
            if (first) { first = false; return span('t-cmd', tok); }
            if (/^-/.test(tok)) return span('t-flag', tok);
            if (/^https?:\/\//.test(tok)) return span('t-url', tok);
            return esc(tok);
        }).join('');
    };

    const iniLine = (line) => {
        if (/^\s*#/.test(line)) return span('t-c', line);
        if (/^\s*\[.*\]\s*$/.test(line)) return span('t-sec', line);
        const eq = line.indexOf('=');
        if (eq < 0) return esc(line);
        const key = line.slice(0, eq);
        let value = line.slice(eq + 1);
        let comment = '';
        const m = value.match(/^(.*?)(\s+#.*)$/);
        if (m) { value = m[1]; comment = m[2]; }
        return span('t-key', key) + span('t-eq', '=') + esc(value) + (comment ? span('t-c', comment) : '');
    };

    // bash blocks may hold a here-document (e.g. a .repo file): its lines are coloured as ini, up to the delimiter
    const bashBlock = (text) => {
        let until = null;
        return text.split('\n').map((line) => {
            if (until) {
                if (line.trim() === until) { until = null; return span('t-op', line); }
                return iniLine(line);
            }
            const m = line.match(/<<\s*'?(\w+)'?/);
            if (m) until = m[1];
            return bashLine(line);
        }).join('\n');
    };

    document.querySelectorAll('code[data-lang]').forEach((el) => {
        el.innerHTML = el.dataset.lang === 'ini'
            ? el.textContent.split('\n').map(iniLine).join('\n')
            : bashBlock(el.textContent);
    });

    /* ---------- Live Braille throughput graph ---------- */
    const out = document.querySelector('[data-braille]');
    if (!out) return;

    const ROWS = 4;              // text rows
    const DOTS = ROWS * 4;       // vertical dot resolution
    const qpsEl = document.querySelector('[data-qps]');
    const avgEl = document.querySelector('[data-avg]');

    // Braille dot bits by [column][row]
    const BITS = [[0x01, 0x02, 0x04, 0x40], [0x08, 0x10, 0x20, 0x80]];

    let cols = 0;
    let samples = [];
    let q = 340;
    let drift = 0;
    let total = 0;
    let count = 0;

    const nextSample = () => {
        // a wandering, bursty QPS signal
        drift = drift * 0.82 + (Math.random() - 0.5) * 38;
        if (Math.random() < 0.06) drift += (Math.random() < 0.5 ? -1 : 1) * 110;
        q = Math.min(560, Math.max(90, q + drift));
        total += q;
        count += 1;
        return q;
    };

    const measure = () => {
        const probe = document.createElement('span');
        probe.textContent = '⣿'.repeat(20);
        out.textContent = '';
        out.appendChild(probe);
        const charW = probe.getBoundingClientRect().width / 20 || 9;
        out.textContent = '';
        cols = Math.max(10, Math.floor(out.clientWidth / charW));
        const need = cols * 2;
        while (samples.length < need) samples.unshift(nextSample());
        if (samples.length > need) samples = samples.slice(-need);
    };

    const render = () => {
        const min = 60;
        const max = 600;
        const level = (v) => Math.round(((v - min) / (max - min)) * (DOTS - 1));
        const grid = Array.from({ length: ROWS }, () => new Array(cols).fill(0));
        let prev = level(samples[0]);
        samples.forEach((v, i) => {
            const y = level(v);
            const lo = Math.min(prev, y);
            const hi = Math.max(prev, y);
            const c = Math.floor(i / 2);
            const sub = i % 2;
            for (let d = lo; d <= hi; d++) {
                const fromTop = DOTS - 1 - d;
                grid[Math.floor(fromTop / 4)][c] |= BITS[sub][fromTop % 4];
            }
            prev = y;
        });
        out.textContent = grid.map((row) => row.map((b) => String.fromCharCode(0x2800 + b)).join('')).join('\n');
        if (qpsEl) qpsEl.textContent = samples[samples.length - 1].toFixed(1);
        if (avgEl && count) avgEl.textContent = (total / count).toFixed(1);
    };

    measure();
    render();

    let resizeTimer;
    window.addEventListener('resize', () => {
        clearTimeout(resizeTimer);
        resizeTimer = setTimeout(() => { measure(); render(); }, 150);
    });

    if (reduceMotion) return;

    let visible = true;
    if ('IntersectionObserver' in window) {
        new IntersectionObserver((entries) => {
            visible = entries[0].isIntersecting;
        }).observe(out);
    }

    setInterval(() => {
        if (!visible || document.hidden) return;
        samples.push(nextSample());
        samples.shift();
        render();
    }, 1000);
})();
