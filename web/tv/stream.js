"use strict";
// stream.js: keeps the latest protocol.State coming in.
//  - Server-Sent Events from /api/v1/stream ("event: state", a full State each time,
//    with an id that counts the server's publishes; "event: ping" every 20 s with the
//    server's time and the latest id).
//  - If the stream fails: poll /api/v1/state (every 5 s, slowing to 30 s while it keeps
//    failing), and retry the stream with exponential backoff (1 s .. 60 s, with jitter).
//  - A stream that has sent pings before and then goes quiet for 65 s is treated as
//    dropped (a cable pulled out leaves it "open"), and reconnected.
//  - "event: replaced": a newer stream of this same display took this one's place (the
//    display link is open on another screen, or this TV reloaded elsewhere). No polling
//    then, and one retry of the stream after about REPLACED_MS: an unattended TV comes
//    back by itself once the other screen is gone, and two screens on one link take
//    turns at most once a minute instead of fighting.
//  - ?view=<name> asks for that view's state (docs/protocol.md "Views"); a display the
//    server assigns a view to gets that one whatever this says.
//  - ?state=<url> polls a static JSON file instead (testing without a server).
// Stream.offlineSince() returns the time of the last contact once the server
// has been unreachable for more than 30 s, else null. Stream.status() says more,
// for the status display (status.js).

const Stream = (() => {
  // ?view=<name> on the page: the view (a named subset of the repos) to ask the server
  // for. "tv", "guide" and "states" are the page's own modes, never a view's name.
  const VIEW_Q = (() => {
    const v = new URLSearchParams(location.search).get("view");
    return v && !["tv", "guide", "states"].includes(v) ? "?view=" + encodeURIComponent(v) : "";
  })();
  const STREAM_URL = "/api/v1/stream" + VIEW_Q, STATE_URL = "/api/v1/state" + VIEW_Q;
  const POLL_MS = 5000, POLL_MAX_MS = 30000, OFFLINE_MS = 30000, QUIET_MS = 65000, REPLACED_MS = 60000;
  let onState = () => {}, es = null, pollTimer = null, pollUrl = null, pollFails = 0, failures = 0, sseOpen = false;
  let lastOk = 0, lastState = 0, isStatic = false; const started = Date.now();
  let nextStreamAt = 0, nextPollAt = 0, retryTimer = null;
  let replacedAt = 0; // when another screen of this display took the stream (0: it has not)
  // For the status display: since when the server has been failing (the first failed attempt
  // since the last contact; 0 while it answers), and since when it has answered without a
  // gap (the first contact after the last failure).
  let downSince = 0, upSince = 0;
  // Pings (servers that send them): when the last one came, its time and seq, and the id of the newest state.
  let pingSeen = false, lastPing = 0, pingSeq = 0, stateId = 0, behindSince = 0;
  let clockDiff = null; // server time minus this screen's clock, ms, at the last receipt

  function contact() {
    const t = Date.now();
    if (!upSince || downSince) upSince = t; // after a failure: up again from now
    downSince = 0; lastOk = t;
  }
  function failed() { if (!downSince) downSince = Date.now(); }
  function handle(text, id) {
    let s;
    try { s = JSON.parse(text); } catch (e) { console.warn("branchwall: bad state JSON", e); return; }
    contact(); lastState = Date.now();
    if (id != null) { stateId = id; if (stateId >= pingSeq) behindSince = 0; }
    if (s && typeof s === "object") {
      const gen = Date.parse(s.generated_at);
      if (!pingSeen && isFinite(gen)) clockDiff = gen - Date.now();
      onState(s);
    }
  }
  function onPing(e) {
    let d = {};
    try { d = JSON.parse(e.data) || {}; } catch (x) { /* an empty ping still counts */ }
    contact(); pingSeen = true; lastPing = Date.now();
    const t = Date.parse(d.t);
    if (isFinite(t)) clockDiff = t - Date.now();
    if (typeof d.seq === "number") {
      pingSeq = d.seq;
      if (pingSeq > stateId) { if (!behindSince) behindSince = Date.now(); } else behindSince = 0;
    }
  }

  // Polling: every POLL_MS while it works, backing off to POLL_MAX_MS while it fails.
  function poll() {
    pollTimer = null;
    fetch(pollUrl, { cache: "no-store" })
      .then(r => (r.ok ? r.text() : Promise.reject(new Error("HTTP " + r.status))))
      .then(t => { pollFails = 0; handle(t); })
      .catch(e => { pollFails++; failed(); console.warn("branchwall: could not fetch the state, retrying:", e.message); })
      .finally(() => { if (pollUrl) schedulePoll(); });
  }
  function schedulePoll() {
    if (pollTimer) return;
    const ms = Math.min(POLL_MAX_MS, POLL_MS * Math.pow(2, Math.max(0, pollFails - 1)));
    nextPollAt = Date.now() + ms;
    pollTimer = setTimeout(poll, ms);
  }
  function startPolling(url) { if (pollUrl) return; pollUrl = url; poll(); }
  function stopPolling() { pollUrl = null; nextPollAt = 0; if (pollTimer) { clearTimeout(pollTimer); pollTimer = null; } }

  function dropStream() {
    sseOpen = false; failed(); replacedAt = 0;
    if (es) { es.close(); es = null; }
    failures++;
    startPolling(STATE_URL);
    const delay = Math.min(60000, 1000 * Math.pow(2, Math.min(failures - 1, 6))) * (0.75 + Math.random() * 0.5);
    nextStreamAt = Date.now() + delay;
    clearTimeout(retryTimer);
    retryTimer = setTimeout(connect, delay);
  }
  // Replaced by another screen of this display: quiet until one retry, with jitter so two
  // screens drift apart rather than swap in step.
  function onReplaced() {
    console.warn("branchwall: this display is open on another screen; trying again in a minute");
    sseOpen = false; replacedAt = Date.now(); failures = 0;
    if (es) { es.close(); es = null; }
    stopPolling();
    const delay = REPLACED_MS * (0.9 + Math.random() * 0.2);
    nextStreamAt = Date.now() + delay;
    clearTimeout(retryTimer);
    retryTimer = setTimeout(connect, delay);
  }
  function connect() {
    nextStreamAt = 0;
    if (!window.EventSource) { startPolling(STATE_URL); return; }
    es = new EventSource(STREAM_URL);
    es.addEventListener("open", () => { sseOpen = true; contact(); });
    es.addEventListener("state", e => {
      failures = 0; sseOpen = true; replacedAt = 0; stopPolling();
      const id = e.lastEventId !== "" && isFinite(Number(e.lastEventId)) ? Number(e.lastEventId) : null;
      handle(e.data, id);
    });
    es.addEventListener("ping", onPing);
    es.addEventListener("replaced", onReplaced);
    es.onerror = dropStream;
  }
  // The watchdog: a stream that pinged before and has been silent for QUIET_MS is dead.
  setInterval(() => {
    if (es && sseOpen && pingSeen && Date.now() - lastOk > QUIET_MS) { console.warn("branchwall: the stream went quiet; reconnecting"); dropStream(); }
  }, 1000);

  function start(cb, staticUrl) {
    onState = cb;
    if (staticUrl) { isStatic = true; startPolling(staticUrl); }
    else connect();
  }
  function offlineSince() {
    if (sseOpen || replacedAt) return null;
    const last = lastOk || started;
    return Date.now() - last > OFFLINE_MS ? last : null;
  }
  // For the status display: everything in Date.now() milliseconds.
  //  connected: the server answered, and nothing has failed since.
  //  lastContact: the last state, ping or poll (or when the page started).
  //  downSince: since when attempts have been failing (0 while connected). A brief blip
  //    makes this recent even when the last ping was a while ago.
  //  upSince: since when it has been connected without a gap (0 while not).
  //  nextRetry: when the next attempt (stream or poll) is due, or 0.
  //  behindSince: when pings first said a newer state exists than the one we have (0: not behind).
  //  clockDiff: server time minus this screen's clock, from the last ping or state (null: unknown).
  //  replaced: when another screen of this display took the stream (0: not replaced).
  function status() {
    const t = Date.now(), last = lastOk || started;
    const connected = lastOk > 0 && !downSince;
    const due = [nextStreamAt, pollUrl ? nextPollAt : 0].filter(x => x > 0);
    return {
      connected, lastContact: last, downSince, upSince: connected ? upSince : 0, everConnected: lastOk > 0,
      nextRetry: due.length ? Math.min(...due) : 0, lastState, pingSeen, lastPing, behindSince,
      clockDiff, static: isStatic, started, replaced: replacedAt,
    };
  }
  // viewQuery: "?view=<name>" when the page shows a view, else "", for any other state request.
  return { start, offlineSince, status, viewQuery: VIEW_Q };
})();
