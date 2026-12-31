// The setup page (setup/). A setup link from the Simple Sip Phone module for MikoPBX normally opens
// the app straight away; this page is shown when it can't: no app yet, or opened on a computer.
// It shows the account from the link's # part, which never leaves the browser, but never the password.
// Link: setup/#v=1&s=<server>&u=<extension>&p=<password>&t=udp|tcp&n=<name>, each value percent-encoded.
document.addEventListener('DOMContentLoaded', function () {
  var details = document.getElementById('setup-details');
  var empty = document.getElementById('setup-empty');
  if (!details || !empty) return;

  var fragment = location.hash.replace(/^#/, '');
  var values = {};
  fragment.split('&').forEach(function (pair) {
    var at = pair.indexOf('=');
    if (at < 1) return;
    try {
      values[pair.slice(0, at)] = decodeURIComponent(pair.slice(at + 1));
    } catch (e) { /* not percent-encoded properly: leave it out */ }
  });

  if (!values.s || !values.u) {
    empty.hidden = false;
    return;
  }
  function show(id, text) { document.getElementById(id).textContent = text; }
  show('setup-extension', values.n ? values.u + ' · ' + values.n : values.u);
  show('setup-server', values.s);
  show('setup-transport', (values.t || 'udp').toUpperCase());
  show('setup-password', values.p ? 'In the link (not shown here)' : 'Not in the link: your administrator gives it to you');
  document.getElementById('setup-open').href = 'simplesipphone://setup#' + fragment;
  details.hidden = false;
});
