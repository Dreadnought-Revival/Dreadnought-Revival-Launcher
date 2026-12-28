// Stands in for the launcher behind the page, for the layout check. CASE, MODE
// and LONG are set before this script.
const longName = 'Dreadnought Revival Community Test Server With A Very Long Name Indeed';
const serverName = LONG ? longName : 'Example Server';
const serverIP = '203.0.113.57';
const list = [
  { id: 'a', name: serverName, description: 'The main server, hosted for the community, with a description long enough to wrap', address: 'server.example.org', selected: true },
  { id: 'b', name: 'Second Example Server', description: 'Another one', address: 'other.example.net' },
];
if (MODE === 'browser') window.dnBrowser = true;
else window.dnWindow = () => {};
const signedIn = !['signin', 'signin-error', 'reset', 'reset-code', 'servers', 'cert', 'cert-failed', 'cert-failed-pc', 'offline-signin'].includes(CASE);
const P = v => Promise.resolve(v);
window.dnInit = () => P({
  signedIn, username: 'Captain Example', identifier: '', server: 'server.example.org', serverIP,
  game: { path: 'C:\\Program Files (x86)\\Steam\\steamapps\\common\\Dreadnought', source: 'Steam', gwogMod: CASE === 'gwog' ? ['wer.dll'] : [] },
  logUpload: true, version: 'dev', language: '', languages: [{ code: 'de', name: 'Deutsch' }], offlineSync: false,
  servers: { list, current: serverName, source: 'online' },
  cert: CASE.startsWith('cert') ? { name: 'Example Server Root CA', fingerprint: 'AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89', source: 'list', server: serverName } : null,
});
window.dnCerts = () => P([{ server: serverName, name: 'Example Root CA', lastUsed: '2 January 2026', sha256: 'ab', current: true },
  { server: 'Offline mode (this PC)', name: 'Offline', lastUsed: '2 January 2026', sha256: 'cd' }]);
window.dnCleanCerts = () => P({});
window.dnCheckUpdate = () => {};
window.dnSetOption = () => P(true);
window.dnNews = () => setTimeout(() => dnNewsResult(CASE === 'noserver'
  ? { online: false, serverIP, error: 'Get "https://mmog.greybox.sixfoot.live/launcher/news": dial tcp 203.0.113.57:443: connectex: No connection could be made because the target machine actively refused it.' }
  : { online: true, serverIP, tiles: [{ title: 'Welcome to the Private Server', body: 'Good hunting.' },
      { title: 'Server status', section_size: 'half', body: 'All systems are running.' }] }), 30);
window.dnPatchNotes = () => setTimeout(() => dnPatchNotesResult({ patreon: 'https://example.org', link: 'https://example.org',
  notes: [{ date: '2 January 2026', html: '<ul><li>Team Deathmatch: a change described in one rather long line so that it wraps.</li></ul>' }] }), 40);
const installed = ['offline-ready', 'offline-update', 'offline-remove', 'offline-sent'].includes(CASE);
window.dnOfflineInfo = () => P({ installed, outdated: CASE === 'offline-update', downloading: CASE === 'offline-download', sizeBytes: CASE === 'offline-nointernet' ? 0 : 19 << 20,
  saveDate: installed ? '2 January 2026 18:30' : '', newProfile: !installed, localProfile: CASE === 'offline-ready', hasProfile: true,
  waiting: CASE === 'offline-sent' ? 1 : 0, name: 'Captain Example' });
window.dnOfflineCheck = () => setTimeout(() => dnOfflineCheckResult(CASE === 'offline-nointernet'
  ? { ok: false, error: 'GitHub cannot be reached. Check your internet connection and try again.' }
  : { ok: true }), 30);
window.dnOfflineProgress = () => P({ downloading: true, done: 7 << 20, total: 19 << 20 });
window.dnSaveQuestion = () => setTimeout(() => dnSaveQuestionResult({ ask: CASE === 'savebox' }), 80);

// What each case does once the page is up.
const actions = {
  'signin-error': () => {
    say('register-msg', 'That captain name is taken already. Pick another one and try again, or sign in instead.', 'bad');
    say('login-msg', 'The email address or the password is wrong.', 'bad');
    // A "Show" link some browsers or extensions add after a password field.
    for (const id of ['login-pw', 'reg-pw']) { const a = document.createElement('a'); a.href = '#'; a.textContent = 'Show'; a.style.cssText = 'display:block;width:28px;background:red'; $(id).after(a); }
  },
  // The longest failure text (certfail.go), as Play shows it after a restart.
  'cert-failed-pc': () => { offerPC(true); say('certmsg', 'Windows accepted the certificate but still does not trust it. Use "Install for this PC": Windows asks for administrator rights. To add it by hand: open %LOCALAPPDATA%\\DreadnoughtPrivateServer\\dreadnought-server-ca.crt > Install Certificate > Local Machine > Place all certificates in the following store > Trusted Root Certification Authorities.'); },
  'cert-failed': () => say('certmsg', 'Windows refused the certificate: A certificate chain processed, but terminated in a root certificate which is not trusted by the trust provider. (error 0x800b0109). Security software or a Windows policy may be blocking it: allow it there, then try again. To add it by hand: open %LOCALAPPDATA%\\DreadnoughtPrivateServer\\dreadnought-server-ca.crt > Install Certificate > Current User > Place all certificates in the following store > Trusted Root Certification Authorities.'),
  'servers': () => openServers(),
  'reset': () => openReset(),
  'reset-code': () => { openReset(); dnResetResult({ ok: true, step: 'send' }); },
  'settings': () => openSettings(),
  'offline-signin': () => openOffline(),
  'offline-missing': () => openOffline(),
  'offline-nointernet': () => openOffline(),
  'offline-download': () => openOffline(),
  'offline-ready': () => openOffline(),
  'offline-update': () => openOffline(),
  'offline-sent': async () => { await openOffline(); dnSendOfflineLogsResult({ ok: true, message: 'The server cannot be reached. Your offline logs are kept on this PC and sent at your next online sign-in.' }); },
  'offline-remove': async () => { await openOffline(); askRemoveOffline(); },
};
window.dnOfflineInfoReady = true;
addEventListener('load', () => setTimeout(async () => { if (actions[CASE]) await actions[CASE](); setTimeout(layoutCheck, 700); }, 300));

// What must hold on every screen.
function layoutCheck() {
  const problems = [];
  const visible = e => e.getClientRects().length && getComputedStyle(e).visibility !== 'hidden';
  const rect = e => e.getBoundingClientRect();
  const name = e => e.tagName.toLowerCase() + (e.id ? '#' + e.id : '') + (e.className && typeof e.className === 'string' ? '.' + e.className.split(' ').join('.') : '') + ' "' + (e.textContent || '').trim().slice(0, 30) + '"';
  const overlap = (a, b) => Math.min(a.right, b.right) - Math.max(a.left, b.left) > 1 && Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top) > 1;
  const overlay = ['settings', 'offlinebox', 'savebox'].map($).find(visible);
  const frame = rect($('frame'));
  // 1. Nothing of a box leaves it; its text is not cut without an ellipsis.
  for (const box of document.querySelectorAll('.box, .state-box, #panel')) {
    if (!visible(box)) continue;
    const b = rect(box), scrolls = box.scrollHeight > box.clientHeight + 1 && getComputedStyle(box).overflowY === 'auto';
    for (const e of box.querySelectorAll('*')) {
      if (!visible(e) || e.closest('#certlist span, select')) continue;
      const r = rect(e);
      if (r.left < b.left - 1 || r.right > b.right + 1 || (!scrolls && (r.top < b.top - 1 || r.bottom > b.bottom + 1))) problems.push('outside its box: ' + name(e));
      const cs = getComputedStyle(e);
      if (e.clientWidth && e.scrollWidth > e.clientWidth + 1 && cs.overflowX !== 'visible' && cs.textOverflow !== 'ellipsis' && !['INPUT', 'SELECT', 'DIV'].includes(e.tagName)) problems.push('cut off: ' + name(e));
    }
    if (box.scrollWidth > box.clientWidth + 1) problems.push('wider than itself: ' + name(box));
    if (b.left < frame.left - 1 || b.right > frame.right + 1 || b.top < frame.top - 1 || b.bottom > frame.bottom + 1) problems.push('box outside the window: ' + name(box));
  }
  // 2. In a box, texts, fields and buttons do not lie on each other.
  for (const box of document.querySelectorAll('.box, .state-box')) {
    if (!visible(box)) continue;
    const parts = [...box.querySelectorAll('input, button, label.key, .error, .option, h1, h2, p, a, .path, .fp, select')].filter(visible)
      .filter(e => !(e.classList.contains('error') && !e.textContent));
    for (let i = 0; i < parts.length; i++) for (let j = i + 1; j < parts.length; j++) {
      const a = parts[i], c = parts[j];
      if (a.contains(c) || c.contains(a)) continue;
      if (overlap(rect(a), rect(c))) problems.push('overlap: ' + name(a) + ' / ' + name(c));
    }
  }
  // 3. The row under the screen and the footer are rows of their own.
  if (!overlay) {
    const rows = [$('offlinelink'), $('signin-server')].filter(visible);
    const foot = [...document.querySelectorAll('.copyright, #where')].filter(visible);
    for (const a of rows) {
      for (const f of foot) if (overlap(rect(a), rect(f))) problems.push('overlap: ' + name(a) + ' / footer');
      for (const b of document.querySelectorAll('.box, .state-box, #carousel, #panel')) if (visible(b) && overlap(rect(a), rect(b))) problems.push('overlap: ' + name(a) + ' / ' + name(b));
    }
    for (const f of foot) for (const b of document.querySelectorAll('.box, #carousel, #panel')) if (visible(b) && overlap(rect(f), rect(b))) problems.push('overlap: footer / ' + name(b));
    if (rows.length === 2 && overlap(rect(rows[0]), rect(rows[1]))) problems.push('overlap: server line / Play offline');
    if (!visible($('offlinelink'))) problems.push('no "Play offline"');
  }
  const foot = [...document.querySelectorAll('.copyright, #where')];
  if (overlap(rect(foot[0]), rect(foot[1]))) problems.push('overlap: attribution / server name');
  for (const f of foot) if (rect(f).bottom > frame.bottom + 1 || rect(f).right > frame.right + 1) problems.push('footer outside the window');
  if (foot[0].scrollWidth > foot[0].clientWidth + 1) problems.push('attribution line cut');
  const brand = document.querySelector('.brand span');
  if (brand.scrollWidth > brand.clientWidth + 1) problems.push('wordmark cut');
  if (frame.right > innerWidth + 1 || frame.bottom > innerHeight + 1 || frame.left < -1 || frame.top < -1) problems.push('the window cuts the layout off');
  const out = document.createElement('pre');
  out.id = 'layoutcheck';
  out.hidden = true; // else it is a flex item beside the frame in the browser layout
  out.textContent = JSON.stringify({ font: document.fonts.check('300 20px Teko') && [...document.fonts].some(f => f.family.replace(/"/g, '') === 'Teko'), problems: [...new Set(problems)] });
  document.body.append(out);
}
