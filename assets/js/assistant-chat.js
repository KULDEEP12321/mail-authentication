(() => {
  function bind(page) {
    const form = page.querySelector("#chat-form");
    if (!form) return;
    const prompt = form.elements.namedItem("prompt");
    const log = page.querySelector("#chat-log");
    const ask = form.querySelector('button[type="submit"]');
    const error = form.querySelector('[role="alert"]');
    const choices = page.querySelector("#chat-senders");
    const original = prompt.value;
    const hideChoices = (hidden) => {
      if (!choices) return;
      choices.hidden = hidden;
      choices.previousElementSibling.hidden = hidden;
    };
    let pending = false;

    choices?.addEventListener("click", (event) => {
      const button = event.target.closest("[data-draft-sender]");
      if (!button || pending || prompt.value !== original) return;
      prompt.value = button.dataset.draftSender + ": " + original;
      hideChoices(true);
      form.requestSubmit();
    });
    prompt.addEventListener("input", () => {
      hideChoices(prompt.value !== original);
    });

    form.addEventListener("submit", async (event) => {
      event.preventDefault();
      if (pending || !prompt.value.trim()) return;
      const body = new URLSearchParams(new FormData(form));
      const message = prompt.value;
      const fragment = page.querySelector("#chat-pending").content.cloneNode(true);
      fragment.querySelector("p").textContent = message;
      const bubbles = Array.from(fragment.children);
      pending = true;
      error.hidden = true;
      ask.disabled = true;
      prompt.readOnly = true;
      prompt.value = "";
      hideChoices(true);
      log.append(fragment);
      bubbles.at(-1).scrollIntoView({ block: "nearest" });

      try {
        const response = await fetch(form.action, {
          method: "POST",
          headers: { "X-Kuldeep-Chat": "inline", "X-CSRF-Token": body.get("_csrf") },
          body,
          mode: "same-origin",
        });
        if (!response.ok && response.status !== 409) throw new Error();
        const doc = new DOMParser().parseFromString(await response.text(), "text/html");
        const next = doc.querySelector("main#assistant-page");
        if (!next) throw new Error();
        page.replaceWith(next);
        bind(next);
        const target = next.querySelector("#chat-senders, [role=status]") ||
          next.querySelector("#chat-log article:last-child") || next;
        target.scrollIntoView({ block: "nearest" });
        next.querySelector("#chat-prompt")?.focus({ preventScroll: true });
      } catch {
        // The server may have committed a draft. Never replay a lost response.
        bubbles.forEach((bubble) => bubble.remove());
        prompt.value = message;
        hideChoices(message !== original);
        prompt.readOnly = false;
        ask.disabled = false;
        pending = false;
        error.hidden = false;
        error.scrollIntoView({ block: "nearest" });
      }
    });
  }

  const page = document.querySelector("#assistant-page");
  if (page) bind(page);
})();
