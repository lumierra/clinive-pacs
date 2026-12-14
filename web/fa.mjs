// Font Awesome Free: salin CSS + font solid/regular saja (tanpa brands) ke static/fa.
import { mkdirSync, copyFileSync, readFileSync, writeFileSync } from 'node:fs';
const src = 'node_modules/@fortawesome/fontawesome-free';
const out = '../internal/web/static/fa';
mkdirSync(out + '/webfonts', { recursive: true });
const css = ['fontawesome.min.css', 'solid.min.css', 'regular.min.css']
  .map(f => readFileSync(`${src}/css/${f}`, 'utf8')).join('\n');
writeFileSync(out + '/fa.css', css.replaceAll('../webfonts/', 'webfonts/'));
for (const f of ['fa-solid-900.woff2', 'fa-regular-400.woff2']) copyFileSync(`${src}/webfonts/${f}`, `${out}/webfonts/${f}`);
console.log('font awesome free → static/fa');
