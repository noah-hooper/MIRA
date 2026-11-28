import { api } from "./desktop.mjs";

export function connectionControls(el, make, changed, onAccountChanged, onHistoryScope) {
  let current = null,
    loading = false,
    epoch = 0,
    loaded = "",
    timer;
  const mode = el("chat-mode"),
    model = el("model"),
    effort = el("effort");
  const usage = (u = {}) => {
    const details = el("usage-detail");
    details.replaceChildren();
    const total = (u.input_tokens || 0) + (u.output_tokens || 0),
      replies = u.replies || 0;
    details.append(
      make("strong", "This MIRA session"),
      make(
        "p",
        replies +
          " completed " +
          (replies === 1 ? "reply" : "replies") +
          (total ? " · " + total.toLocaleString() + " reported tokens" : ""),
      ),
    );
    const i = u.input_tokens || 0,
      o = u.output_tokens || 0;
    const ring = el("usage-ring"),
      hasCapacity = u.lastWindow > 0;
    const percent = hasCapacity
      ? Math.round((100 * u.lastInput) / u.lastWindow)
      : 0;
    ring.style.setProperty("--used", Math.min(100, Math.max(0, percent)) + "%");
    ring.classList.toggle("has-data", hasCapacity);
    ring.title = hasCapacity
      ? (mode.value === "gemini" ? "Model context used in the last Gemini turn" : "Input context used by the last request")
      : "Open this session’s reported usage";
    el("usage-label").textContent = hasCapacity
      ? "Context " + percent + "%"
      : total
        ? "Usage · " + total.toLocaleString() + " tokens"
        : "Usage";
    if (total)
      details.append(
        make(
          "p",
          i.toLocaleString() + " input · " + o.toLocaleString() + " output",
        ),
      );
    if (u.lastWindow > 0) {
      const bar = make("progress");
      bar.max = u.lastWindow;
      bar.value = u.lastInput;
      bar.setAttribute("aria-label", "Last request context used");
      details.append(
        make(
          "p",
          "Last request · " +
            u.lastModel +
            " · " +
            Math.round((100 * u.lastInput) / u.lastWindow) +
            "% of model context",
        ),
        bar,
      );
    }
    if (mode.value === "plan")
      details.append(
        make(
          "p",
          "See Manage usage for your ChatGPT plan allowance and app limits.",
        ),
      );
  };
  function effortOptions(prefer = "") {
    const choice = current?.models?.find((m) => m.id === model.value);
    effort.replaceChildren();
    const opt = (value, label) => {
      const o = make("option", label);
      o.value = value;
      effort.append(o);
    };
    opt("", "Model default");
    for (const e of choice?.efforts || [])
      opt(e, e[0].toUpperCase() + e.slice(1));
    effort.value = choice?.efforts?.includes(prefer)
      ? prefer
      : choice?.default || "";
    effort.disabled = !choice?.efforts?.length;
    changed();
  }
  const ready = () =>
    (!loading && model.value && current?.sharing && !current.limited);
  function paint(prev = "", prevEffort = "") {
    const local = mode.value === "local",
      gemini = mode.value === "gemini",
      s = current || {};
    el("gemini-setup").hidden = !gemini || !s.needsCLI;
    el("connect").hidden = local || s.sharing || (gemini && s.needsCLI);
    el("connect").textContent = gemini ? "Connect with Google" : "Continue with ChatGPT";
    el("disconnect").textContent = gemini ? "Disconnect" : "Sign out";
    el("disconnect").hidden = local || !s.signed;
    el("switch-account").hidden = local || gemini || s.signed || !s.email;
    el("connect").disabled = loading;
    el("disconnect").disabled = loading;
    el("account-state").textContent = gemini
      ? (s.signed ? "Connected through Google Antigravity" : "Gemini through Google Antigravity")
      : local
      ? "Ollama on this computer"
      : s.signed
        ? s.email || "Connected to ChatGPT"
        : "Use your ChatGPT plan";
    el("model-options").hidden = !s.sharing || !s.models?.length;
    el("usage-controls").hidden = (!local && !s.signed);
    el("manage-usage").hidden = local || gemini;
    el("account-detail").textContent =
      s.detail ||
      (s.limited
        ? "ChatGPT usage limit reached. Review Manage usage, then refresh."
        : s.sharing
          ? s.sessionOnly
            ? "Connected for this session."
            : ""
          : local
            ? "Start Ollama with a downloaded chat model."
            : "");
    const provider = local ? "Ollama" : gemini ? "Gemini" : "ChatGPT";
    el("chat-preferences").textContent = !local && !s.signed && !loading
      ? "Connect " + provider + "…" : provider;
    el("mode-note").textContent = local
        ? "Chat stays on this computer. Select code to focus a question or replace a passage."
        : "Chat shares recent messages and the highlighted code or project context. The attachment beside the composer shows the source for the next message.";
    if (!gemini && s.signed && !s.sharing && !s.detail)
      el("account-detail").textContent =
        "Signed in. Allow ChatGPT plan usage to ask a question.";
    if (s.sharing && !local && !gemini && !s.detail && !s.limited)
      el("account-detail").textContent =
        "Using ChatGPT plan" + (s.sessionOnly ? " · session-only sign-in" : "");
    if (!prev && s.preference) {
      prev = s.preference.model;
      prevEffort = s.preference.effort;
    }
    model.replaceChildren();
    for (const item of s.models || []) {
      const opt = make("option", item.name);
      opt.value = item.id;
      model.append(opt);
    }
    if ([...model.options].some((o) => o.value === prev)) model.value = prev;
    effortOptions(prevEffort);
    usage(s.usage);
    changed();
  }
  async function action(path, data = {}, silent = false) {
    const id = ++epoch,
      engine = mode.value,
      prev = model.value,
      prevEffort = effort.value;
    loading = true;
    changed();
    el("connect").disabled = true;
    el("disconnect").disabled = true;
    if (!silent)
      el("account-detail").textContent =
        (path === "login" || path === "gemini/connect")
          ? "Finish sign-in in your browser."
          : "Checking connection…";
    try {
      const s = await api(path, data);
      if (id !== epoch || engine !== mode.value) return;
      if (["login","logout","gemini/connect","gemini/disconnect"].includes(path)) onAccountChanged();
      current = s;
      loaded = engine;
      loading = false;
      onHistoryScope?.(engine,engine==="local"?"local":s.historyKey||"");
      paint(prev, prevEffort);
    } catch (e) {
      if (id !== epoch) return;
      loading = false;
      if (path === "logout" || path === "gemini/disconnect") {
        current = null;
        onAccountChanged();onHistoryScope?.(engine,"");
      }
      paint(prev, prevEffort);
      el("account-detail").textContent = e.message;
    }
  }
  function open(force = false) {
    if (!force && (loaded === mode.value || loading)) return;
    action(mode.value === "local" ? "local/models" : mode.value === "gemini" ? "gemini/status" : "connection", {
      refresh: force,
      resume: force,
    });
  }
  let prefQueue = Promise.resolve();
  function savePreference() {
    const selection = {
      provider: mode.value,
      model: model.value,
      effort: effort.value,
    };
    prefQueue = prefQueue
      .then(() => api("preference", selection))
      .catch(() => {});
  }
  model.onchange = () => {
    effortOptions();
    savePreference();
  };
  effort.onchange = () => {
    changed();
    savePreference();
  };
  el("gemini-setup").onclick = () => api("help", {topic:"gemini"}).catch(e => { el("account-detail").textContent = e.message; });
  el("connect").onclick = () => action(mode.value === "gemini" ? "gemini/connect" : "login");
  el("switch-account").onclick = () => action("login", { fresh: true });
  el("disconnect").onclick = () => action(mode.value === "gemini" ? "gemini/disconnect" : "logout");
  el("manage-usage").onclick = () =>
    api("help", { topic: "usage" }).catch(
      (e) => (el("account-detail").textContent = e.message),
    );
  el("refresh-models").onclick = () => open(true);
  return {
    open,
    ready,
    switchMode() {
      clearTimeout(timer);
      epoch++;
      loading = false;
      loaded = "";
      current = null;
      paint();
      open();
    },
    async ask(q, c, h, signal, intent, target, writeup) {
      const choice = model.value,
        strength = effort.value,
        engine = mode.value,
        session = epoch;
      const payload = {
        doc: c.doc,
        question: q,
        intent, writeup, editTarget:target?.text, destination:target?.location,
        model: choice,
        effort: strength,
        context: {
          scope:c.scope, file: c.file,
          workspace:c.workspace && ["Workspace "+c.workspace.name, "Files: "+c.workspace.manifest.join(", "), c.workspace.partial?"Partial coverage. File ranges below are excerpts.":"All listed files included.", ...c.workspace.files.map(f=>"--- "+f.path+" (from line "+f.from+") ---\n"+f.text)].join("\n"),
          range: c.range,
          selection: c.passage.slice(0, 4000),
          nearby: c.nearby,
          symbol: c.card?.label,
          note: [
            c.card?.summary,
            ...(c.card?.requires || []),
            c.card?.gives,
            c.card?.use,
            c.card?.signature,
          ]
            .filter(Boolean)
            .join(" · ")
            .slice(0, 1500),
          before: c.before?.text,
          after: c.after?.text,
          diagnostic: c.diagnostic, catalog:c.catalog, readings:c.readings, lookupFinal:c.lookupFinal,
        },
        history: h.map(m => {
          let text = m.text;
          if (m.edits && m.applied) text += "\nApplied to draft:\n" + m.edits.map(e => e.new).join("\n");
          if (text.length > 6000) text = text.slice(0,3000) + "\n[…]\n" + text.slice(-2900);
          return {role:m.role, range:m.range, text};
        }),
      };
      try {
        const r = await api(
          engine === "local" ? "local/ask" : engine === "gemini" ? "gemini/ask" : "ask",
          payload,
          signal,
        );
        if (session === epoch && current) {
          current.usage = r.usage;
          usage(r.usage);
        }
        return r;
      } catch (e) {
        if (session === epoch && engine === "gemini")
          action("gemini/status", {}, true);
        else if (engine === "plan" && !signal.aborted && session === epoch)
          action("connection", {}, true);
        throw e;
      }
    },
  };
}
