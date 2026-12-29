"use strict";
// Waits until the program itself answers instead of the page of the start.
(() => {
  const step = document.getElementById("step");
  const check = async () => {
    try {
      const answer = await fetch("/ready", { cache: "no-store" });
      if (answer.ok) return location.replace("/");
      const text = (await answer.json()).step;
      if (text && text !== step.textContent) step.textContent = text;
    } catch {} // the port changes hands
    setTimeout(check, 250);
  };
  check();
})();
