const k = "mira.local.session";
const fragment = location.hash.slice(1);
if (/^[a-f0-9]{48}$/.test(fragment)) {
  sessionStorage.setItem(k, fragment);
  history.replaceState(null, "", location.pathname + location.search);
}
const token = sessionStorage.getItem(k);
export function openReferencePopup(url) {
  const reader = window.open("", "_blank", "popup,width=1000,height=720");
  if (!reader) return null;
  try {
    reader.opener = null;
    // Browsers copy session storage into a new same-origin window before detaching it.
    reader.sessionStorage.removeItem(k);
    reader.location.replace(url);
    return reader;
  } catch (error) {
    reader.close();
    throw error;
  }
}
export async function api(action, data = {}, signal) {
  if (!token)
    throw Error(
      "Open MIRA from its desktop launcher to start a private session.",
    );
  const res = await fetch("/api/" + action, {
    method: "POST",
    credentials: "omit",
    cache: "no-store",
    signal,
    headers: {
      "Content-Type": "application/json",
      "X-MIRA-Session": token,
    },
    body: JSON.stringify(data),
  });
  if (res.status === 403)
    throw Error("This desktop session has ended. Reopen MIRA.");
  const result = await res.json();
  if (!res.ok)
    throw Error(result.error || "The desktop request did not finish.");
  return result;
}
export function flushDraft(data) { sendOnExit("draft/save",data); }
export function sendOnExit(action,data) {
  const body = JSON.stringify(data);
  if (!token || new Blob([body]).size > 61000) return;
  fetch("/api/"+action, {
    method: "POST",
    credentials: "omit",
    keepalive: true,
    headers: {
      "Content-Type": "application/json",
      "X-MIRA-Session": token,
    },
    body,
  }).catch(() => {});
}
export function leave() {
  if (!token) return;
  fetch("/api/leaving", {
    method: "POST",
    keepalive: true,
    credentials: "omit",
    headers: { "X-MIRA-Session": token },
    body: "{}",
  }).catch(() => {});
}
