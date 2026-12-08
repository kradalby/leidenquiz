// Copy buttons: data-copy names the element whose value goes to the clipboard.
document.addEventListener("click", (e) => {
  const btn = e.target.closest("button[data-copy]");
  if (!btn) return;
  navigator.clipboard
    .writeText(document.getElementById(btn.dataset.copy).value)
    .then(() => {
      btn.textContent = "Copied";
    });
});
