// The menu button on narrow screens. Without JavaScript the menu links are shown as a row instead
// (the page's head swaps the "no-js" class for "js" before anything is drawn).
document.addEventListener('DOMContentLoaded', function () {
  var button = document.querySelector('.nav-toggle');
  var links = document.getElementById('nav-links');
  if (!button || !links) return;
  function set(open) {
    links.classList.toggle('open', open);
    button.setAttribute('aria-expanded', open ? 'true' : 'false');
  }
  button.addEventListener('click', function () { set(!links.classList.contains('open')); });
  links.addEventListener('click', function (event) { if (event.target.closest('a')) set(false); });
  document.addEventListener('keydown', function (event) { if (event.key === 'Escape') set(false); });
});
