"use strict";
// Every page works without this file, except for the numbers under the pointer.
(() => {
  // Tooltips of charts. The same numbers are in the table under each of them.
  for (const box of document.querySelectorAll(".chart-box")) {
    const tip = document.createElement("div");
    tip.className = "tip";
    tip.hidden = true;
    box.append(tip);
    const show = column => {
      const strong = document.createElement("strong");
      strong.textContent = column.dataset.text;
      const lines = [column.dataset.name, ...column.dataset.lines.split("|").filter(Boolean)].map(text => {
        const line = document.createElement("div");
        line.textContent = text;
        return line;
      });
      tip.replaceChildren(strong, ...lines);
      tip.hidden = false;
      const frame = box.getBoundingClientRect(), bar = column.querySelector(".bar").getBoundingClientRect();
      const left = bar.left + bar.width / 2 - frame.left - tip.offsetWidth / 2;
      tip.style.left = Math.max(0, Math.min(left, frame.width - tip.offsetWidth)) + "px";
      const above = bar.top - frame.top - tip.offsetHeight - 8;
      tip.style.top = Math.max(-tip.offsetHeight / 2, above) + "px";
    };
    for (const column of box.querySelectorAll(".column")) {
      column.addEventListener("pointerenter", () => show(column));
      column.addEventListener("focus", () => show(column));
      column.addEventListener("pointerleave", () => { tip.hidden = true; });
      column.addEventListener("blur", () => { tip.hidden = true; });
    }
  }

  for (const button of document.querySelectorAll("[data-copy]")) {
    button.addEventListener("click", async () => {
      const source = document.querySelector(button.dataset.copy), name = button.textContent;
      try {
        await navigator.clipboard.writeText(source.value);
        button.textContent = button.dataset.copied;
        setTimeout(() => { button.textContent = name; }, 2000);
      } catch { // no permission: show the list to copy by hand
        source.hidden = false;
        source.select();
      }
    });
  }

  for (const select of document.querySelectorAll("[data-submit]")) select.addEventListener("change", () => select.form.requestSubmit());

  // A link to a problem opens it.
  const openTarget = () => {
    const target = location.hash && document.getElementById(decodeURIComponent(location.hash.slice(1)));
    if (target instanceof HTMLDetailsElement) target.open = true;
  };
  addEventListener("hashchange", openTarget);
  openTarget();

  const progress = document.querySelector("[data-progress]");
  if (progress?.dataset.busy === "true") {
    const bar = progress.querySelector("progress"), text = progress.querySelector("span");
    const ask = async () => {
      try {
        const answer = await (await fetch(progress.dataset.progress)).json();
        if (!answer.busy) return location.reload();
        text.textContent = answer.text;
        if (answer.share > 0) bar.value = answer.share; else bar.removeAttribute("value");
      } catch {} // the program may be starting again
      setTimeout(ask, 2000);
    };
    ask();
  }
})();
