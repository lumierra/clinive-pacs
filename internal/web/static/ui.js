// Komponen UI bersama (konsep Clinive RME): toast, modal konfirmasi, topbar melayang,
// Pengaturan Tampilan, ubah password. Dimuat sebelum Alpine (keduanya defer, urutan terjaga).
(function () {
  const csrf = () => (document.querySelector('meta[name="csrf-token"]') || {}).content || '';
  const esc = s => String(s ?? '').replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));

  // ---------- toast ----------
  const TOAST = {
    success: ['bg-green-100 text-green-600', 'border-l-green-500', 'bg-green-500', 'fa-check'],
    error: ['bg-red-100 text-red-600', 'border-l-red-500', 'bg-red-500', 'fa-xmark'],
    info: ['bg-blue-100 text-blue-600', 'border-l-blue-500', 'bg-blue-500', 'fa-info'],
    warning: ['bg-amber-100 text-amber-600', 'border-l-amber-500', 'bg-amber-500', 'fa-triangle-exclamation'],
  };
  window.showToast = function (judul, pesan = '', jenis = 'success', lama = 4500) {
    const wadah = document.getElementById('toast-container');
    if (!wadah) return;
    const [ikonWarna, garis, bar, ikon] = TOAST[jenis] || TOAST.info;
    const el = document.createElement('div');
    el.className = `relative w-full overflow-hidden rounded-lg border-l-4 ${garis} bg-white opacity-0 shadow-lg transition-all duration-500 translate-x-8 pointer-events-auto sm:w-96`;
    el.setAttribute('role', jenis === 'error' ? 'alert' : 'status');
    el.innerHTML = `<div class="flex items-start gap-3 px-4 py-3">
        <div class="flex h-10 w-10 flex-shrink-0 items-center justify-center rounded-full text-lg ${ikonWarna}"><i class="fa-solid ${ikon}"></i></div>
        <div class="min-w-0 flex-1 py-0.5"><p class="text-sm font-semibold text-gray-900">${esc(judul)}</p>${pesan ? `<p class="mt-0.5 text-xs text-gray-600 break-words">${esc(pesan)}</p>` : ''}</div>
        <button type="button" class="-mr-1 rounded p-1 text-gray-400 hover:text-gray-600" aria-label="Tutup"><i class="fa-solid fa-xmark"></i></button>
      </div><div class="absolute bottom-0 left-0 h-1 ${bar}" style="width:100%;transition:width ${lama}ms linear"></div>`;
    wadah.appendChild(el);
    const tutup = () => { el.classList.add('opacity-0', 'translate-x-8'); setTimeout(() => el.remove(), 500); };
    el.querySelector('button').onclick = tutup;
    requestAnimationFrame(() => {
      el.classList.remove('opacity-0', 'translate-x-8');
      requestAnimationFrame(() => (el.querySelector('div.absolute').style.width = '0%'));
    });
    setTimeout(tutup, lama);
  };

  // ---------- salin ke clipboard (juga jalan di http LAN tanpa HTTPS) ----------
  window.salinTeks = async function (t) {
    try {
      if (navigator.clipboard && window.isSecureContext) await navigator.clipboard.writeText(t);
      else {
        const ta = document.createElement('textarea');
        ta.value = t; ta.setAttribute('readonly', ''); ta.style.position = 'fixed'; ta.style.opacity = '0';
        document.body.appendChild(ta); ta.select(); document.execCommand('copy'); ta.remove();
      }
      showToast('Disalin', 'Teks sudah ada di clipboard', 'success', 2000);
    } catch (e) { showToast('Gagal menyalin', 'Blok teksnya lalu salin manual (Ctrl+C)', 'error'); }
  };

  // ---------- konfirmasi (pengganti confirm() bawaan) ----------
  const WARNA = {
    emerald: ['bg-emerald-100 text-emerald-700', 'bg-emerald-700 hover:bg-emerald-800'],
    amber: ['bg-amber-100 text-amber-700', 'bg-amber-500 hover:bg-amber-600'],
    red: ['bg-red-100 text-red-600', 'bg-red-600 hover:bg-red-700'],
    sky: ['bg-sky-100 text-sky-700', 'bg-sky-600 hover:bg-sky-700'],
  };
  let aktif = null;
  window.konfirmasi = function ({ judul, sub = '', ikon = 'fa-circle-question', warna = 'emerald', tombol = 'Ya, lanjutkan', ikonTombol = 'fa-check', tombolBatal = 'Batal' } = {}) {
    const m = document.getElementById('ckModal');
    if (!m) return Promise.resolve(window.confirm(judul));
    if (aktif) aktif(false);
    const [ik, tb] = WARNA[warna] || WARNA.emerald;
    const $ = id => document.getElementById(id);
    $('ckJudul').textContent = judul || 'Lanjutkan?';
    $('ckSub').textContent = sub;
    $('ckSub').classList.toggle('hidden', !sub);
    $('ckIkonWadah').className = `flex h-11 w-11 flex-shrink-0 items-center justify-center rounded-2xl ${ik}`;
    $('ckIkon').className = `fa-solid ${ikon} text-lg`;
    $('ckYa').className = `inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold text-white shadow-sm focus:outline-none focus:ring-2 focus:ring-gray-300 focus:ring-offset-2 ${tb}`;
    $('ckYa').innerHTML = `<i class="fa-solid ${ikonTombol}"></i>`;
    $('ckYa').append(document.createTextNode(tombol));
    $('ckBatal').textContent = tombolBatal;
    m.classList.remove('hidden'); m.classList.add('flex');
    setTimeout(() => $('ckYa').focus(), 50);
    return new Promise(selesai => {
      const kunci = e => {
        if (e.key === 'Escape') { e.preventDefault(); tutup(false); }
        else if (e.key === 'Enter') { e.preventDefault(); tutup(true); }
      };
      const tutup = h => {
        m.classList.add('hidden'); m.classList.remove('flex');
        document.removeEventListener('keydown', kunci, true);
        aktif = null; selesai(h);
      };
      aktif = tutup;
      document.addEventListener('keydown', kunci, true);
      m.onclick = e => {
        const t = e.target.closest('[data-ck]');
        if (e.target === m || t?.dataset.ck === 'batal') tutup(false);
        else if (t?.dataset.ck === 'ya') tutup(true);
      };
    });
  };

  // hx-confirm="Judul" + data-ck-sub / data-ck-warna / data-ck-tombol / data-ck-ikon → modal konfirmasi
  document.addEventListener('htmx:confirm', e => {
    if (!e.detail.question) return;
    e.preventDefault();
    const d = e.detail.elt.dataset;
    konfirmasi({ judul: e.detail.question, sub: d.ckSub || '', warna: d.ckWarna || 'emerald', tombol: d.ckTombol || 'Ya, lanjutkan',
      ikon: d.ckIkon || 'fa-circle-question', ikonTombol: d.ckIkonTombol || 'fa-check' })
      .then(ok => ok && e.detail.issueRequest(true));
  });
  document.addEventListener('htmx:responseError', e => {
    const st = e.detail.xhr.status;
    if (st === 401) return;
    const teks = (e.detail.xhr.responseText || '').slice(0, 200);
    showToast(st === 403 ? 'Akses ditolak' : 'Gagal memproses', st === 403 ? teks : 'Coba lagi atau muat ulang halaman', 'error');
  });
  document.addEventListener('htmx:sendError', () => showToast('Koneksi terputus', 'Periksa jaringan lalu coba lagi', 'error'));

  // ---------- topbar melayang saat discroll ----------
  const topbar = () => {
    const t = document.getElementById('topbar');
    if (t) t.classList.toggle('melayang', window.scrollY > 24);
  };
  window.addEventListener('scroll', topbar, { passive: true });
  document.addEventListener('DOMContentLoaded', topbar);

  // ---------- Alpine: Pengaturan Tampilan & ubah password ----------
  document.addEventListener('alpine:init', () => {
    const html = document.documentElement;
    const bawaan = { lebar: 'normal', menu: 'atas', huruf: 'kecil', tema: 'clinive' };

    Alpine.data('tampilan', () => ({
      buka: false,
      p: { lebar: html.dataset.lebar, menu: html.dataset.menu, huruf: html.dataset.huruf, tema: html.dataset.tema },
      status: 'Tersimpan di akun Anda, ikut di semua perangkat.',
      timer: null,
      pilih(k, v) { this.p[k] = v; this.terapkan(); },
      reset() { this.p = { ...bawaan }; this.terapkan(); },
      terapkan() {
        for (const k in this.p) html.dataset[k] = this.p[k];
        this.status = 'Menyimpan…';
        clearTimeout(this.timer);
        this.timer = setTimeout(() => this.simpan(), 400);
      },
      async simpan() {
        try {
          const r = await fetch('/tampilan', { method: 'POST', headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrf() }, body: JSON.stringify(this.p) });
          if (!r.ok) throw new Error(r.status);
          this.status = 'Tersimpan di akun Anda, ikut di semua perangkat.';
        } catch (e) {
          this.status = 'Gagal menyimpan, periksa koneksi.';
          showToast('Pengaturan belum tersimpan', 'Periksa koneksi lalu pilih lagi', 'error');
        }
      },
    }));

    // Dropdown custom (padanan x-customSelect Clinive): <select> asli disembunyikan tapi tetap membawa
    // name + event change, jadi form biasa & htmx (hx-trigger="change") tetap jalan.
    Alpine.data('pilih', (cari = false) => ({
      buka: false, q: '', opsi: [], label: '', nilai: '', cari, aktifIdx: -1,
      init() {
        const sel = this.$refs.sel;
        this.opsi = [...sel.options].map(o => ({ v: o.value, t: o.textContent.trim() }));
        this.sinkron();
        sel.addEventListener('change', () => this.sinkron());
      },
      sinkron() {
        const sel = this.$refs.sel;
        this.nilai = sel.value;
        this.label = sel.options[sel.selectedIndex]?.textContent.trim() || '';
      },
      get tersaring() {
        const q = this.q.toLowerCase();
        return q ? this.opsi.filter(o => o.t.toLowerCase().includes(q)) : this.opsi;
      },
      toggle() {
        this.buka = !this.buka;
        if (this.buka) {
          this.q = '';
          this.aktifIdx = this.tersaring.findIndex(o => o.v === this.nilai);
          this.$nextTick(() => this.cari && this.$refs.q?.focus());
        }
      },
      gerak(d) {
        if (!this.buka) return this.toggle();
        const n = this.tersaring.length;
        if (n) this.aktifIdx = (this.aktifIdx + d + n) % n;
      },
      enter() { if (this.buka && this.tersaring[this.aktifIdx]) this.ambil(this.tersaring[this.aktifIdx]); else this.toggle(); },
      ambil(o) {
        const sel = this.$refs.sel;
        sel.value = o.v;
        sel.dispatchEvent(new Event('change', { bubbles: true }));
        this.buka = false;
        this.$refs.tombol.focus();
      },
    }));

    Alpine.data('gantiPassword', () => ({
      buka: false, kirim: false, galat: '', lihat: false,
      async simpan(form) {
        this.kirim = true; this.galat = '';
        try {
          const r = await fetch('/akun/password', { method: 'POST', headers: { 'X-CSRF-Token': csrf() }, body: new FormData(form) });
          const j = await r.json().catch(() => ({}));
          if (!r.ok) { this.galat = j.error || 'Gagal menyimpan'; return; }
          // sesi diperbarui server (perangkat lain otomatis keluar); muat ulang agar token formulir ikut baru
          form.reset(); this.buka = false;
          showToast('Password diganti', 'Perangkat lain yang memakai akun ini otomatis keluar');
          setTimeout(() => location.reload(), 1200);
        } catch (e) {
          this.galat = 'Koneksi terputus, coba lagi';
        } finally { this.kirim = false; }
      },
    }));

    // Laporan: tombol cepat periode
    Alpine.data('periodeLaporan', () => ({
      pakai(k) {
        const n = new Date(), y = n.getFullYear(), m = n.getMonth();
        const f = d => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
        const [a, b] = { hari: [n, n], bulan: [new Date(y, m, 1), n], lalu: [new Date(y, m - 1, 1), new Date(y, m, 0)], tahun: [new Date(y, 0, 1), n] }[k];
        this.$refs.dari.value = f(a); this.$refs.sampai.value = f(b);
        this.$root.requestSubmit();
      },
    }));

    // Halaman Pengguna (khusus admin)
    Alpine.data('halPengguna', () => ({
      fq: '', fRole: '', fStatus: '', modal: null, f: {}, galat: '', kirim: false, lihat: false,
      cocok(el) {
        const d = el.dataset, q = this.fq.trim().toLowerCase();
        return (!q || (d.username + ' ' + d.nama).toLowerCase().includes(q))
          && (!this.fRole || d.role === this.fRole) && (!this.fStatus || d.aktif === this.fStatus);
      },
      get tampil() { return [...this.$root.querySelectorAll('tbody tr[data-username]')].filter(el => this.cocok(el)).length; },
      get kosong() { return this.tampil === 0; },
      dari(el) {
        const d = el.closest('[data-username]').dataset;
        return { username: d.username, nama: d.nama, role: d.role, sip: d.sip, aktif: d.aktif === '1', saya: d.saya === '1' };
      },
      buka(m, f) { this.f = f; this.galat = ''; this.lihat = false; this.modal = m; },
      tambah() { this.buka('form', { baru: true, username: '', nama: '', role: 'RADIOGRAFER', sip: '', aktif: true }); },
      ubah(el) { this.buka('form', { ...this.dari(el), baru: false }); },
      resetPw(el) { this.buka('pw', this.dari(el)); },
      acakPw(root) {
        const abc = 'abcdefghjkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789';
        const n = crypto.getRandomValues(new Uint32Array(12));
        const pw = [...n].map(x => abc[x % abc.length]).join('');
        root.querySelectorAll('#u-password, #u-ulang').forEach(i => (i.value = pw));
        this.lihat = true;
      },
      async post(url, data) {
        const r = await fetch(url, { method: 'POST', headers: { 'X-CSRF-Token': csrf() }, body: data });
        const j = await r.json().catch(() => ({}));
        if (r.ok) { location.reload(); return null; }
        return j.error || (r.status === 403 ? 'Akses ditolak, muat ulang halaman' : 'Gagal menyimpan, coba lagi');
      },
      async simpan(form) {
        const u = encodeURIComponent(this.f.username);
        const url = this.modal === 'pw' ? `/pengguna/${u}/password` : this.f.baru ? '/pengguna' : `/pengguna/${u}/ubah`;
        const data = new FormData(form);
        if (this.modal === 'form' && !this.f.baru) data.set('aktif', this.f.aktif ? '1' : '0');
        this.kirim = true; this.galat = '';
        try { this.galat = (await this.post(url, data)) || ''; }
        catch (e) { this.galat = 'Koneksi terputus, coba lagi'; }
        finally { this.kirim = false; }
      },
      async aksi(url, data) {
        try {
          const g = await this.post(url, data);
          if (g) showToast('Tidak bisa diproses', g, 'error', 6000);
        } catch (e) { showToast('Koneksi terputus', 'Periksa jaringan lalu coba lagi', 'error'); }
      },
      async status(el, aktif) {
        const u = this.dari(el);
        const ok = await konfirmasi(aktif
          ? { judul: `Aktifkan ${u.nama}?`, sub: 'Pengguna bisa login lagi dengan password lamanya.', ikon: 'fa-user-check', tombol: 'Aktifkan', ikonTombol: 'fa-user-check' }
          : { judul: `Nonaktifkan ${u.nama}?`, sub: 'Pengguna langsung keluar dan tidak bisa login. Riwayat & laporannya tetap tersimpan.', ikon: 'fa-user-slash', warna: 'amber', tombol: 'Nonaktifkan', ikonTombol: 'fa-user-slash' });
        if (!ok) return;
        const d = new FormData(); d.set('aktif', aktif ? '1' : '0');
        this.aksi(`/pengguna/${encodeURIComponent(u.username)}/status`, d);
      },
      async hapus(el, jmlEks) {
        const u = this.dari(el);
        if (jmlEks > 0) {
          showToast('Tidak bisa dihapus', `${u.nama} sudah menandatangani ${jmlEks} ekspertise. Nonaktifkan saja.`, 'warning', 6000);
          return;
        }
        const ok = await konfirmasi({ judul: `Hapus ${u.nama}?`, sub: `Akun @${u.username} dihapus permanen. Bila hanya ingin memblokir login, pilih Nonaktifkan.`,
          ikon: 'fa-trash-can', warna: 'red', tombol: 'Hapus', ikonTombol: 'fa-trash-can' });
        if (ok) this.aksi(`/pengguna/${encodeURIComponent(u.username)}/hapus`, new FormData());
      },
    }));
    // ---------- Panduan: cari teks per bagian ----------
    Alpine.data('halPanduan', () => ({
      q: '', jumlah: 0, toc: false,
      salin(t) { salinTeks(t); },
      cari() {
        const k = this.q.trim().toLowerCase();
        let n = 0;
        document.querySelectorAll('#pd-isi [data-bab]').forEach(bab => {
          let ada = 0;
          bab.querySelectorAll('[data-bagian]').forEach(el => {
            const cocok = !k || el.textContent.toLowerCase().includes(k);
            el.hidden = !cocok; if (cocok) ada++;
          });
          bab.hidden = !ada; n += ada;
        });
        this.jumlah = n;
      },
    }));
    // ---------- Perangkat ----------
    Alpine.data('halPerangkat', () => ({
      modal: null, f: {}, e: {}, hasil: null, galat: '', kirim: false, fAE: '', fLay: '', fTolak: false, n: 0,
      cocok(el) { const d = el.dataset; return (!this.fAE || d.ae === this.fAE) && (!this.fLay || d.lay === this.fLay) && (!this.fTolak || d.ok === '0'); },
      get kosong() { const rows = [...this.$root.querySelectorAll('[data-lay]')]; return rows.length > 0 && !rows.some(el => this.cocok(el)); },
      dari(el) { const d = el.closest('[data-id]').dataset; return { id: d.id, ae: d.ae, nama: d.nama, modalitas: d.mod, lokasi: d.lok, alamat: d.alamat, port_echo: d.port, catatan: d.cat }; },
      tutup() { this.modal = null; },
      tambah() { this.f = { baru: true, ae: '', nama: '', modalitas: '', lokasi: '', alamat: '', port_echo: '', catatan: '' }; this.galat = ''; this.modal = 'form'; this.$nextTick(() => document.getElementById('pr-ae').focus()); },
      ubah(el) { this.f = { ...this.dari(el), baru: false }; this.galat = ''; this.modal = 'form'; },
      saring(ae) { this.fAE = ae; document.getElementById('riwayat').scrollIntoView({ behavior: 'smooth', block: 'start' }); },
      async kirimPost(url, data) {
        const res = await fetch(url, { method: 'POST', headers: { 'X-CSRF-Token': csrf() }, body: data || new FormData() });
        const j = await res.json().catch(() => ({}));
        if (!res.ok) throw new Error(j.error || (res.status === 403 ? 'Akses ditolak, muat ulang halaman' : 'Gagal diproses, coba lagi'));
        return j;
      },
      async simpan(form) {
        this.kirim = true; this.galat = '';
        try { await this.kirimPost(this.f.baru ? '/perangkat' : `/perangkat/${this.f.id}/ubah`, new FormData(form)); location.reload(); }
        catch (err) { this.galat = err.message; } finally { this.kirim = false; }
      },
      async hapus(el) {
        const p = this.dari(el);
        const ok = await konfirmasi({ judul: `Hapus ${p.nama || p.ae} dari daftar?`, sub: 'Riwayat gambar dan sambungan tetap tersimpan. Bila alat ini terhubung lagi, ia tercatat ulang otomatis.',
          ikon: 'fa-trash-can', warna: 'red', tombol: 'Hapus', ikonTombol: 'fa-trash-can' });
        if (!ok) return;
        try { await this.kirimPost(`/perangkat/${p.id}/hapus`); location.reload(); }
        catch (err) { showToast('Tidak bisa diproses', err.message, 'error', 6000); }
      },
      echo(el) { const p = this.dari(el); this.e = { ae: p.ae, host: p.alamat, port: p.port_echo || '104' }; this.hasil = null; this.modal = 'echo'; },
      async kirimEcho() {
        this.kirim = true; this.hasil = null;
        const d = new FormData(); d.set('ae', this.e.ae); d.set('host', this.e.host); d.set('port', this.e.port);
        try { this.hasil = await this.kirimPost('/perangkat/echo', d); }
        catch (err) { this.hasil = { ok: false, hasil: err.message, saran: '', durasi_ms: 0 }; }
        finally { this.kirim = false; }
      },
    }));
    // ---------- Pengaturan › Penyedia API ----------
    Alpine.data('halAPI', () => ({
      modal: null, f: {}, r: {}, galat: '', galatWH: '', kirim: false, mengetes: false, hasilTes: null, muatUlang: false,
      salin(t) { salinTeks(t); },
      dari(el) { const d = el.closest('[data-id]').dataset; return { id: d.id, nama: d.nama, keterangan: d.ket }; },
      tutup() {
        if (this.modal === 'rahasia' && this.muatUlang) { location.reload(); return; }
        this.modal = null;
      },
      tambah() { this.f = { baru: true, nama: '', keterangan: '' }; this.galat = ''; this.modal = 'form'; },
      ubah(el) { this.f = { ...this.dari(el), baru: false }; this.galat = ''; this.modal = 'form'; },
      tampilRahasia(judul, sub, nilai, sekali) { this.r = { judul, sub, nilai, sekali }; this.muatUlang = sekali; this.modal = 'rahasia'; },
      async kirimPost(url, data) {
        const res = await fetch(url, { method: 'POST', headers: { 'X-CSRF-Token': csrf() }, body: data || new FormData() });
        const j = await res.json().catch(() => ({}));
        if (!res.ok) throw new Error(j.error || (res.status === 403 ? 'Akses ditolak, muat ulang halaman' : 'Gagal diproses, coba lagi'));
        return j;
      },
      async simpan(form) {
        this.kirim = true; this.galat = '';
        try {
          const url = this.f.baru ? '/pengaturan/klien' : `/pengaturan/klien/${this.f.id}/ubah`;
          const j = await this.kirimPost(url, new FormData(form));
          if (this.f.baru) this.tampilRahasia('Token untuk ' + j.nama, 'Pakai sebagai: Authorization: Bearer <token>', j.token, true);
          else location.reload();
        } catch (e) { this.galat = e.message; } finally { this.kirim = false; }
      },
      async aksi(url, data) {
        try { await this.kirimPost(url, data); location.reload(); }
        catch (e) { showToast('Tidak bisa diproses', e.message, 'error', 6000); }
      },
      async tokenBaru(el) {
        const k = this.dari(el);
        const ok = await konfirmasi({ judul: `Buat token baru untuk ${k.nama}?`, sub: 'Token lama langsung tidak berlaku. Aplikasi yang masih memakai token lama akan ditolak sampai diganti.',
          ikon: 'fa-key', warna: 'amber', tombol: 'Buat token baru', ikonTombol: 'fa-key' });
        if (!ok) return;
        try { const j = await this.kirimPost(`/pengaturan/klien/${k.id}/token`); this.tampilRahasia('Token baru untuk ' + j.nama, 'Token lama sudah tidak berlaku', j.token, true); }
        catch (e) { showToast('Tidak bisa diproses', e.message, 'error', 6000); }
      },
      async status(el, aktif) {
        const k = this.dari(el);
        const ok = await konfirmasi(aktif
          ? { judul: `Aktifkan ${k.nama}?`, sub: 'Token aplikasi ini berlaku lagi.', ikon: 'fa-circle-check', tombol: 'Aktifkan', ikonTombol: 'fa-circle-check' }
          : { judul: `Nonaktifkan ${k.nama}?`, sub: 'Semua request dengan token aplikasi ini langsung ditolak (HTTP 401). Bisa diaktifkan lagi kapan saja.', ikon: 'fa-ban', warna: 'amber', tombol: 'Nonaktifkan', ikonTombol: 'fa-ban' });
        if (!ok) return;
        const d = new FormData(); d.set('aktif', aktif ? '1' : '0');
        this.aksi(`/pengaturan/klien/${k.id}/status`, d);
      },
      async hapus(el) {
        const k = this.dari(el);
        const ok = await konfirmasi({ judul: `Hapus klien ${k.nama}?`, sub: 'Tokennya langsung tidak berlaku dan tidak bisa dikembalikan. Riwayat log tetap tersimpan.',
          ikon: 'fa-trash-can', warna: 'red', tombol: 'Hapus', ikonTombol: 'fa-trash-can' });
        if (ok) this.aksi(`/pengaturan/klien/${k.id}/hapus`);
      },
      async simpanWH(form) {
        this.kirim = true; this.galatWH = '';
        try { await this.kirimPost('/pengaturan/webhook', new FormData(form)); location.reload(); }
        catch (e) { this.galatWH = e.message; } finally { this.kirim = false; }
      },
      async tes() {
        this.mengetes = true; this.hasilTes = null;
        try { this.hasilTes = await this.kirimPost('/pengaturan/webhook/tes'); }
        catch (e) { this.hasilTes = { ok: false, status: 0, durasi_ms: 0, error: e.message }; }
        finally { this.mengetes = false; }
      },
      async lihatSecret() {
        try { const j = await this.kirimPost('/pengaturan/webhook/secret/lihat'); this.tampilRahasia('Secret webhook', 'Untuk verifikasi X-Bridge-Signature di SIMRS', j.secret, false); }
        catch (e) { showToast('Tidak bisa ditampilkan', e.message, 'error', 6000); }
      },
      async secretBaru(sudahAda) {
        const ok = await konfirmasi({ judul: sudahAda ? 'Ganti secret webhook?' : 'Buat secret khusus webhook?',
          sub: 'Mulai sekarang semua webhook ditandatangani dengan secret baru. SIMRS harus memakai secret baru ini, kalau tidak, verifikasi tanda tangan di SIMRS akan gagal.',
          ikon: 'fa-rotate', warna: 'amber', tombol: sudahAda ? 'Ganti' : 'Buat', ikonTombol: 'fa-key' });
        if (!ok) return;
        try { const j = await this.kirimPost('/pengaturan/webhook/secret'); this.tampilRahasia('Secret webhook baru', 'Berikan ke tim SIMRS', j.secret, true); }
        catch (e) { showToast('Tidak bisa diproses', e.message, 'error', 6000); }
      },
    }));

    // ---------- Pengaturan › Katalog Pemeriksaan ----------
    Alpine.data('halKatalog', () => ({
      modal: false, f: {}, galat: '', kirim: false, q: '', daftar: [],
      init() { this.daftar = [...this.$root.querySelectorAll('tbody [data-kode]')].map(e => (e.dataset.kode + ' ' + e.dataset.nama + ' ' + e.dataset.mod).toLowerCase()); },
      cocok(el) { const q = this.q.trim().toLowerCase(); if (!q) return true; const d = el.dataset; return (d.kode + ' ' + d.nama + ' ' + d.mod).toLowerCase().includes(q); },
      get kosong() { const q = this.q.trim().toLowerCase(); return q !== '' && this.daftar.length > 0 && !this.daftar.some(t => t.includes(q)); },
      // meniru dcmtk.Clean: tanpa aksen, tanpa karakter khusus DICOM, spasi dirapikan, dipotong
      dicom(t, n) { return (t || '').normalize('NFD').replace(/[\u0300-\u036f]/g, '').replace(/[^\x20-\x7e]/g, ' ').replace(/[\^=\[\]\\]/g, ' ').replace(/\s+/g, ' ').trim().slice(0, n); },
      dari(el) { const d = el.closest('[data-kode]').dataset; return { kode: d.kode, nama: d.nama, modalitas: d.mod, station_ae: d.ae, template_temuan: d.tt, template_kesan: d.tk, pakai: +d.pakai }; },
      tutup() { this.modal = false; },
      tambah() { this.f = { baru: true, kode: '', nama: '', modalitas: 'DX', station_ae: '', template_temuan: '', template_kesan: '' }; this.galat = ''; this.modal = true; this.$nextTick(() => document.getElementById('kt-kode').focus()); },
      ubah(el) { this.f = { ...this.dari(el), baru: false }; this.galat = ''; this.modal = true; },
      async kirimPost(url, data) {
        const res = await fetch(url, { method: 'POST', headers: { 'X-CSRF-Token': csrf() }, body: data || new FormData() });
        const j = await res.json().catch(() => ({}));
        if (!res.ok) throw new Error(j.error || (res.status === 403 ? 'Akses ditolak, muat ulang halaman' : 'Gagal diproses, coba lagi'));
        return j;
      },
      async simpan(form) {
        this.kirim = true; this.galat = '';
        try {
          const url = this.f.baru ? '/pengaturan/katalog' : `/pengaturan/katalog/${encodeURIComponent(this.f.kode)}/ubah`;
          await this.kirimPost(url, new FormData(form)); location.reload();
        } catch (e) { this.galat = e.message; } finally { this.kirim = false; }
      },
      async aksi(url, data) {
        try { await this.kirimPost(url, data); location.reload(); }
        catch (e) { showToast('Tidak bisa diproses', e.message, 'error', 6000); }
      },
      async status(el, aktif) {
        const k = this.dari(el);
        const ok = await konfirmasi(aktif
          ? { judul: `Aktifkan ${k.nama}?`, sub: 'Pemeriksaan ini bisa dipesan lagi dari SIMRS dan order manual.', ikon: 'fa-circle-check', tombol: 'Aktifkan', ikonTombol: 'fa-circle-check' }
          : { judul: `Nonaktifkan ${k.nama}?`, sub: `Order baru dengan kode ${k.kode} akan ditolak (SIMRS menerima pesan galat). Order yang sudah ada tidak terpengaruh.`, ikon: 'fa-ban', warna: 'amber', tombol: 'Nonaktifkan', ikonTombol: 'fa-ban' });
        if (!ok) return;
        const d = new FormData(); d.set('aktif', aktif ? '1' : '0');
        this.aksi(`/pengaturan/katalog/${encodeURIComponent(k.kode)}/status`, d);
      },
      async hapus(el) {
        const k = this.dari(el);
        const ok = await konfirmasi({ judul: `Hapus ${k.nama}?`, sub: `Kode ${k.kode} dihapus dari katalog. Belum pernah dipakai di order, jadi tidak ada riwayat yang hilang.`,
          ikon: 'fa-trash-can', warna: 'red', tombol: 'Hapus', ikonTombol: 'fa-trash-can' });
        if (ok) this.aksi(`/pengaturan/katalog/${encodeURIComponent(k.kode)}/hapus`);
      },
    }));

    // ---------- Pengaturan › Pencocokan Gambar ----------
    Alpine.data('halCocok', (awal, bawaanP) => {
      const kunci = f => JSON.stringify([!!f.aktif, +f.jendela_jam, !!f.cek_modalitas, !!f.abaikan_nol_depan]);
      return {
        f: { ...awal }, awalKunci: kunci(awal), bawaanKunci: kunci(bawaanP), galat: '', kirim: false, mencoba: false,
        sim: { rm: '', mod: 'DX', hasil: null },
        get berubah() { return kunci(this.f) !== this.awalKunci; },
        get samaBawaan() { return this.awalKunci === this.bawaanKunci && !this.berubah; },
        async kirimPost(url, data) {
          const res = await fetch(url, { method: 'POST', headers: { 'X-CSRF-Token': csrf() }, body: data || new FormData() });
          const j = await res.json().catch(() => ({}));
          if (!res.ok) throw new Error(j.error || (res.status === 403 ? 'Akses ditolak, muat ulang halaman' : 'Gagal diproses, coba lagi'));
          return j;
        },
        async simpan(form) {
          this.kirim = true; this.galat = '';
          try { await this.kirimPost('/pengaturan/pencocokan', new FormData(form)); location.reload(); }
          catch (e) { this.galat = e.message; } finally { this.kirim = false; }
        },
        async bawaan() {
          const ok = await konfirmasi({ judul: 'Kembalikan aturan ke bawaan?', sub: 'Aktif, rentang ±24 jam, modalitas harus serasi, nol di depan diabaikan.', ikon: 'fa-rotate-left', warna: 'amber', tombol: 'Kembalikan', ikonTombol: 'fa-rotate-left' });
          if (!ok) return;
          try { await this.kirimPost('/pengaturan/pencocokan/bawaan'); location.reload(); }
          catch (e) { showToast('Tidak bisa diproses', e.message, 'error', 6000); }
        },
        async simulasi() {
          if (!this.sim.rm.trim()) { this.sim.hasil = { hasil: 'Isi No RM dulu', warna: 'abu' }; return; }
          this.mencoba = true;
          try { this.sim.hasil = await this.kirimPost('/pengaturan/pencocokan/simulasi', new FormData(this.$refs.form)); }
          catch (e) { this.sim.hasil = { hasil: e.message, warna: 'merah' }; }
          finally { this.mencoba = false; }
        },
      };
    });
    // ---------- Pengaturan › Format Worklist ----------
    Alpine.data('halWorklist', (awal, bawaanF, mods) => {
      const isi = x => { const f = JSON.parse(JSON.stringify(x)); f.modalitas = f.modalitas || {}; (mods || []).forEach(m => { f.modalitas[m] = f.modalitas[m] || ''; }); return f; };
      const kunci = f => { const m = {}; Object.keys(f.modalitas || {}).sort().forEach(k => { if (f.modalitas[k] && f.modalitas[k] !== k) m[k] = f.modalitas[k]; });
        return JSON.stringify([f.acc_prefix, f.acc_tanggal, +f.acc_digit, !!f.nama_besar, f.no_rm, f.deskripsi, !!f.dokter, f.charset, m]); };
      return {
        f: isi(awal), awalKunci: kunci(isi(awal)), bawaanKunci: kunci(isi(bawaanF)), p: {}, memuat: false, kirim: false, galat: '', urut: 0,
        get berubah() { return kunci(this.f) !== this.awalKunci; },
        get samaBawaan() { return this.awalKunci === this.bawaanKunci && !this.berubah; },
        get contohAcc() { const d = new Date(); const y = String(d.getFullYear()), mo = String(d.getMonth() + 1).padStart(2, '0'), da = String(d.getDate()).padStart(2, '0');
          const tgl = this.f.acc_tanggal === 'YYYYMMDD' ? y + mo + da : y.slice(2) + mo + da;
          return (this.f.acc_prefix || '') + tgl + '1'.padStart(+this.f.acc_digit || 4, '0'); },
        get panjangAcc() { return this.contohAcc.length; },
        async kirimPost(url, data) {
          const res = await fetch(url, { method: 'POST', headers: { 'X-CSRF-Token': csrf() }, body: data || new FormData() });
          const j = await res.json().catch(() => ({}));
          if (!res.ok) throw new Error(j.error || (res.status === 403 ? 'Akses ditolak, muat ulang halaman' : 'Gagal diproses, coba lagi'));
          return j;
        },
        async pratinjau() {
          await this.$nextTick();
          const n = ++this.urut; this.memuat = true;
          try { const j = await this.kirimPost('/pengaturan/worklist/pratinjau', new FormData(this.$refs.form)); if (n === this.urut) { this.p = j; this.galat = ''; } }
          catch (e) { if (n === this.urut) this.galat = e.message; }
          finally { if (n === this.urut) this.memuat = false; }
        },
        async simpan(form) {
          const ok = await konfirmasi({ judul: 'Simpan format worklist?', sub: 'Semua order yang masih menunggu langsung ditulis ulang dengan format baru. Alat akan melihat data baru saat daftar pasien di-refresh.',
            ikon: 'fa-floppy-disk', tombol: 'Simpan & terapkan', ikonTombol: 'fa-check' });
          if (!ok) return;
          this.kirim = true; this.galat = '';
          try { await this.kirimPost('/pengaturan/worklist', new FormData(form)); location.reload(); }
          catch (e) { this.galat = e.message; window.scrollTo({ top: 0, behavior: 'smooth' }); } finally { this.kirim = false; }
        },
        async bawaan() {
          const ok = await konfirmasi({ judul: 'Kembalikan ke format bawaan?', sub: 'Accession RAD+YYMMDD+4 digit, nama huruf besar, No RM apa adanya, tanpa pengalihan modalitas. Order menunggu ditulis ulang.',
            ikon: 'fa-rotate-left', warna: 'amber', tombol: 'Kembalikan', ikonTombol: 'fa-rotate-left' });
          if (!ok) return;
          try { await this.kirimPost('/pengaturan/worklist/bawaan'); location.reload(); }
          catch (e) { showToast('Tidak bisa diproses', e.message, 'error', 6000); }
        },
      };
    });

    // ---------- Pengaturan › Identitas DICOM ----------
    Alpine.data('halDICOM', () => ({
      aeBaru: '', galatAlias: '', kirim: false, mengetes: false, hasil: null,
      salin(t) { salinTeks(t.trim()); },
      async kirimPost(url, data) {
        const res = await fetch(url, { method: 'POST', headers: { 'X-CSRF-Token': csrf() }, body: data || new FormData() });
        const j = await res.json().catch(() => ({}));
        if (!res.ok) throw new Error(j.error || (res.status === 403 ? 'Akses ditolak, muat ulang halaman' : 'Gagal diproses, coba lagi'));
        return j;
      },
      async tambahAlias(form) {
        this.kirim = true; this.galatAlias = '';
        try { await this.kirimPost('/pengaturan/dicom/alias', new FormData(form)); location.reload(); }
        catch (e) { this.galatAlias = e.message; } finally { this.kirim = false; }
      },
      async hapusAlias(ae) {
        const ok = await konfirmasi({ judul: `Hapus AE cadangan ${ae}?`, sub: `Alat yang masih memakai AE ${ae} untuk worklist akan ditolak oleh bridge.`,
          ikon: 'fa-trash-can', warna: 'red', tombol: 'Hapus', ikonTombol: 'fa-trash-can' });
        if (!ok) return;
        const d = new FormData(); d.set('ae', ae);
        try { await this.kirimPost('/pengaturan/dicom/alias/hapus', d); location.reload(); }
        catch (e) { showToast('Tidak bisa diproses', e.message, 'error', 6000); }
      },
      async echo(form) {
        this.mengetes = true; this.hasil = null;
        try { this.hasil = await this.kirimPost('/pengaturan/dicom/echo', new FormData(form)); }
        catch (e) { this.hasil = { ok: false, hasil: e.message, saran: '', durasi_ms: 0, detail: '' }; }
        finally { this.mengetes = false; }
      },
    }));

    // ---------- Pengaturan › Log API ----------
    Alpine.data('halLogAPI', () => ({
      modal: false, memuat: false, d: {},
      salin(t) { salinTeks(t); },
      async buka(id) {
        this.d = {}; this.memuat = true; this.modal = true;
        try {
          const r = await fetch(`/pengaturan/log/${id}`);
          const j = await r.json();
          if (!r.ok) throw new Error(j.error || 'Gagal memuat');
          this.d = j;
        } catch (e) { this.modal = false; showToast('Tidak bisa dibuka', e.message, 'error'); }
        finally { this.memuat = false; }
      },
    }));
  });
})();
