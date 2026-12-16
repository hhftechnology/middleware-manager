// Applies the saved theme before the first paint, so a dark choice never
// flashes light. A file rather than an inline script, because the server's
// content security policy allows scripts from this origin only.
;(function () {
  var theme = null
  try {
    theme = localStorage.getItem('mm-theme')
  } catch (e) {
    theme = null
  }
  if (theme !== 'light' && theme !== 'dark') {
    theme = window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'
  }
  document.documentElement.classList.toggle('dark', theme === 'dark')
})()
