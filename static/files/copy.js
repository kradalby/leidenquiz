// Copy buttons: data-copy names the element whose value goes to the clipboard.
// Without clipboard access the text is selected instead, to copy by hand.
document.addEventListener("click", (e) => {
  const btn = e.target.closest("button[data-copy]");
  const box = btn && document.getElementById(btn.dataset.copy);
  if (!box) return;
  const label = btn.dataset.label || (btn.dataset.label = btn.textContent);
  const show = (text) => {
    btn.textContent = text;
    setTimeout(() => (btn.textContent = label), 2000);
  };
  const select = () => {
    box.focus();
    box.select();
    show("Selected, now copy");
  };
  if (!navigator.clipboard) return select();
  navigator.clipboard.writeText(box.value).then(() => show("Copied"), select);
});
