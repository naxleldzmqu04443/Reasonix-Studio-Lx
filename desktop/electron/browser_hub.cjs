"use strict";

const responseError = async (response) => {
  const body = await response.text().catch(() => "");
  let message = body.trim();
  try {
    message = JSON.parse(body)?.error || message;
  } catch {}
  return new Error(message || `Reasonix browser request failed (${response.status})`);
};

const resetBrowserViewport = async (rawURL, token, target, fetcher = fetch) => {
  const base = new URL(String(rawURL));
  base.pathname = "/";
  base.search = "";
  base.hash = "";
  const headers = { cookie: `reasonix_token=${String(token)}` };
  const request = async (path, init = {}) => {
    const response = await fetcher(new URL(path, base), {
      ...init,
      headers: { ...headers, ...(init.headers || {}) },
    });
    if (!response.ok) throw await responseError(response);
    return await response.json();
  };

  const runtimeResult = await request("/runtimes");
  const runtimes = Array.isArray(runtimeResult) ? runtimeResult : runtimeResult.runtimes || [];
  for (const runtime of runtimes) {
    const id = String(runtime?.id || runtime?.runtimeId || "");
    if (!id) continue;
    let tabResult;
    try {
      tabResult = await request(`/rt/${encodeURIComponent(id)}/browser/tabs`);
    } catch {
      continue;
    }
    const tab = (tabResult.tabs || []).find((candidate) => candidate.target === target);
    if (!tab) continue;
    await request(`/rt/${encodeURIComponent(id)}/browser/input`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ tab: tab.id, action: "reset_viewport" }),
    });
    return;
  }
  throw new Error("The browser tab is no longer attached to a Reasonix conversation");
};

// A page a tab opened (target=_blank / window.open) belongs to the same
// conversation and cookie jar as its opener. It replaces the opener tab in
// place: the person goes back with the tab's own Back button, and the agent
// never has to chase a second tab id. The opener tab id is mandatory: an
// empty tab would let Go fall back to whichever tab is active, which may
// belong to another conversation.
const openPopupTab = async (rawURL, token, openerTarget, url, fetcher = fetch) => {
  const base = new URL(String(rawURL));
  base.pathname = "/";
  base.search = "";
  base.hash = "";
  const headers = { cookie: `reasonix_token=${String(token)}` };
  const request = async (path, init = {}) => {
    const response = await fetcher(new URL(path, base), {
      ...init,
      headers: { ...headers, ...(init.headers || {}) },
    });
    if (!response.ok) throw await responseError(response);
    return await response.json();
  };

  const runtimeResult = await request("/runtimes");
  const runtimes = Array.isArray(runtimeResult) ? runtimeResult : runtimeResult.runtimes || [];
  for (const runtime of runtimes) {
    const id = String(runtime?.id || runtime?.runtimeId || "");
    if (!id) continue;
    let tabResult;
    try {
      tabResult = await request(`/rt/${encodeURIComponent(id)}/browser/tabs`);
    } catch {
      continue;
    }
    const opener = (tabResult.tabs || []).find((candidate) => candidate.target === openerTarget);
    if (!opener || !opener.id) continue;
    return await request(`/rt/${encodeURIComponent(id)}/browser/open`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ url, tab: opener.id, newTab: false, fromPopup: true }),
    });
  }
  throw new Error("The popup opener tab is no longer attached to a Reasonix conversation");
};

module.exports = { resetBrowserViewport, openPopupTab };
