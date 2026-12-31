"use strict";
const $ = id => document.getElementById(id);
const IST = "Asia/Kolkata";
const rupees = p => "₹" + ((p || 0) / 100).toLocaleString("en-IN", { maximumFractionDigits: 2 });
const date = s => new Date(s).toLocaleDateString("en-IN", { timeZone: IST, day: "numeric", month: "short", year: "numeric" });
const time = s => new Date(s).toLocaleString("en-IN", { timeZone: IST, day: "numeric", month: "short", hour: "numeric", minute: "2-digit" });
const plural = (n, word) => n + " " + word + (n === 1 ? "" : "s");

// Plain names for the codes used by the API.
const STAGES = [["disbursed", "Disbursed"], ["live", "Live"], ["pre_due", "Due soon"], ["early_dpd", "Overdue"], ["ptp_active", "Promised to pay"], ["cured", "Back on track"], ["closed", "Closed"]];
const STATE = Object.fromEntries(STAGES);
const STATE_TONE = { live: "ok", cured: "ok", pre_due: "info", early_dpd: "bad", ptp_active: "warn" };
const NEXT = { none: "Nothing due", no_contact: "Do not contact", human_review: "Needs a person", due_reminder: "Due-date reminder", missed_reminder: "Missed EMI reminder", bounce_notice: "Bounced debit notice", balance_reminder: "Balance reminder", await_promise: "Wait for the promise" };
const ACTION = { ...NEXT, receipt: "Payment receipt", offer: "Top-up or new-loan offer", statement: "Loan statement notice" };
const OUTCOME = { sent: ["Sent", "ok"], blocked: ["Blocked", "bad"], pending: ["Will retry", "warn"], failed: ["Failed", "bad"], cancelled: ["Cancelled", ""], already_sent: ["Already sent", ""], on_hold: ["On hold", "warn"], nothing_due: ["Nothing due", ""] };
const RULE = { do_not_contact: "Do not contact", open_dispute: "Open dispute", no_marketing_consent: "Marketing consent", outside_contact_hours: "Contact hours", daily_cap: "Daily limit", weekly_cap: "Weekly limit" };
const EVENT = { payment_received: "Record full payment", partial_payment: "Record part payment", debit_bounced: "Record bounced debit", emi_missed: "Mark EMI missed", ptp_created: "Add promise to pay", dispute_raised: "Raise dispute", dispute_resolved: "Resolve dispute", contact_opt_out: "Stop all contact" };
const sentence = s => String(s || "").replace(/\b(blocked by )?(\w+_\w+)\b/g, (all, by, code) => (by || "") + ((RULE[code] || ACTION[code] || STATE[code] || EVENT[code] || code.replaceAll("_", " ")).toLowerCase().replace(/\bemi\b/g, "EMI")));
const capital = s => { const t = sentence(s); return t.charAt(0).toUpperCase() + t.slice(1); };

let token = "", S = null, view = "overview", loanId = "";
try { token = sessionStorage.getItem("token") || ""; } catch { /* storage can be off */ }
const picked = new Set();
const filter = { q: "", state: "", page: 0, sort: "id", desc: false };
const PAGE = 20;

// Builds elements with text only, so data is never run as HTML.
function h(tag, props, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(props || {})) {
    if (k === "class") e.className = v;
    else if (k.startsWith("on")) e.addEventListener(k.slice(2), v);
    else if (k in e && k !== "list") e[k] = v;
    else e.setAttribute(k, v);
  }
  e.append(...kids.flat(Infinity).filter(x => x !== null && x !== undefined && x !== false));
  return e;
}
const button = (text, onclick, cls) => h("button", { type: "button", class: cls || "", onclick }, text);
const badge = (text, tone) => h("span", { class: "badge " + (tone || "") }, text);
const stateBadge = s => badge(STATE[s] || s, STATE_TONE[s]);
const outcomeBadge = o => badge(...(OUTCOME[o] || [o, ""]));
const loanLink = id => id ? h("button", { type: "button", class: "link", onclick: () => go("loan/" + id) }, id) : "All loans";
const card = (title, extra, ...body) => h("section", { class: "card" }, h("header", {}, h("h2", {}, title), extra), ...body);
const empty = text => h("p", { class: "empty" }, text);
const head = (title, sub, ...actions) => h("div", { class: "head" }, h("div", {}, h("h1", {}, title), sub && h("p", { class: "muted" }, sub)), h("div", { class: "actions" }, actions));
const stats = items => h("div", { class: "card stats" }, items.map(([k, v]) => h("div", { class: "stat" }, h("span", {}, k), h("b", {}, v))));
const isAdmin = () => S.role === "admin", canWrite = () => S.role !== "viewer";

function table(cols, rows, none) {
  if (!rows.length) return empty(none);
  return h("div", { class: "scroll" }, h("table", {},
    h("thead", {}, h("tr", {}, cols.map(c => h("th", { scope: "col" }, c)))),
    h("tbody", {}, rows.map(r => h("tr", {}, r.map(c => h("td", {}, c)))))));
}

function toast(text, bad) {
  const t = h("div", { class: "toast" + (bad ? " bad" : "") }, text);
  $("toasts").append(t);
  setTimeout(() => t.remove(), bad ? 8000 : 5000);
}

async function api(path, method = "GET", body) {
  let r;
  try {
    r = await fetch(path, { method, headers: { Authorization: "Bearer " + token }, body: body && JSON.stringify(body) });
  } catch { throw new Error("Can’t reach the server. Check that it is running."); }
  const data = (r.headers.get("Content-Type") || "").includes("json") ? await r.json() : await r.text();
  if (r.status === 401) { signOut("That token wasn’t accepted. Tokens change when the server restarts unless you set them."); throw new Error(""); }
  if (!r.ok) throw new Error(sentence((data.error || "Something went wrong").replace(/^invalid event: /, "")));
  return data;
}

function signOut(why) {
  token = ""; S = null; picked.clear();
  try { sessionStorage.removeItem("token"); } catch { /* storage can be off */ }
  if ($("dialog").open) $("dialog").close();
  $("app").hidden = true; $("bulk").hidden = true; $("login").hidden = false;
  $("login-error").textContent = why || "";
  $("token").focus();
}

async function refresh() {
  S = await api("/state");
  try { sessionStorage.setItem("token", token); } catch { /* storage can be off */ }
  $("login").hidden = true; $("app").hidden = false;
  $("role").textContent = S.role[0].toUpperCase() + S.role.slice(1);
  $("clock-label").textContent = S.demo ? "Demo date" : "Now";
  $("clock").textContent = new Date(S.now).toLocaleString("en-IN", { timeZone: IST, weekday: "short", day: "numeric", month: "short", year: "numeric", hour: "numeric", minute: "2-digit" });
  $("global").replaceChildren(...[
    canWrite() && button("Run cycle", () => act("run"), "primary"),
    isAdmin() && S.demo && button("Next day", () => act("next_day")),
    isAdmin() && button("Send statements", () => act("statement")),
  ].filter(Boolean));
  await render();
}

/* ---------- actions on one, several or all loans ---------- */
const DO = { run: ["Run cycle", "Checks what is due and sends what the rules allow."], next_day: ["Next day", "Moves the demo date forward one day, then runs a cycle."], statement: ["Send statement notice", "Tells the borrower this year’s loan statement is ready. Sent once a year per loan."] };

async function act(action, ids) {
  if (!ids && action === "statement" && !await confirmBox("Send statements to all loans?", "This queues this year’s statement notice for " + plural(S.loans.length, "loan") + ". Contact rules still apply.", "Send statements")) return;
  busy(true);
  try {
    const out = ids ? await api("/loans/actions", "POST", { action, loan_ids: ids })
      : await api({ run: "/run", next_day: "/next-day", statement: "/statements" }[action], "POST");
    await refresh();
    if (ids && ids.length > 1) showResults(DO[action][0], out);
    else if (ids) { const r = out.results[0]; toast(r.loan_id + " · " + (OUTCOME[r.outcome] || [r.outcome])[0] + ": " + sentence(r.detail), r.outcome === "failed"); }
    else toast(DO[action][0] + " done. " + summary(out.summary));
  } catch (e) { if (e.message) toast(e.message, true); }
  busy(false);
}
const summary = s => Object.entries(s).sort((a, b) => b[1] - a[1]).map(([k, n]) => n + " " + (OUTCOME[k] || [k])[0].toLowerCase()).join(", ") + ".";
function busy(on) { for (const b of document.querySelectorAll("#global button,#bulk button,.loan-actions button")) b.disabled = on; }

function showResults(title, out) {
  dialog(title + ": " + plural(out.results.length, "loan"), () => [
    h("p", {}, summary(out.summary)),
    table(["Loan", "Result", "Why"], out.results.map(r => [r.loan_id, outcomeBadge(r.outcome), capital(r.detail)]), ""),
  ]);
}

/* ---------- dialogs ---------- */
function dialog(title, body, submit, label, danger) {
  return new Promise(done => {
    const d = $("dialog"), err = h("p", { class: "error", role: "alert" });
    let result = false;
    const form = h("form", { onsubmit: async e => {
      e.preventDefault(); err.textContent = "";
      const b = form.querySelector("[type=submit]"); b.disabled = true;
      try { if (submit) await submit(form); result = true; d.close(); } catch (x) { err.textContent = x.message; }
      b.disabled = false;
    } }, h("h1", {}, title), body(), submit && err,
      h("div", { class: "actions" }, submit && button("Cancel", () => d.close()), h("button", { type: "submit", class: danger ? "danger" : "primary" }, label || "Close")));
    d.replaceChildren(form);
    d.onclose = () => done(result);
    d.showModal();
  });
}
const confirmBox = (title, text, label, danger) => dialog(title, () => h("p", {}, text), async () => {}, label, danger);

async function sendEvent(l, type) {
  const ev = { id: "ui-" + crypto.getRandomValues(new Uint32Array(3)).join("-"), type, loan_id: l.id };
  const send = async () => {
    const r = await api("/events", "POST", ev);
    await refresh();
    toast(l.id + " · Saved. Stage: " + (STATE[r.state] || r.state));
  };
  const balance = l.emi_paise - (l.paid_paise || 0);
  if (type === "partial_payment") return dialog("Record part payment", () => h("div", { class: "field" },
    h("label", { htmlFor: "amount" }, "Amount received (₹)"), h("input", { id: "amount", type: "number", min: "1", max: String(balance / 100), step: "0.01", required: true }),
    h("p", { class: "muted small" }, "Balance on this EMI: " + rupees(balance))), async () => { ev.amount_paise = Math.round($("amount").value * 100); await send(); }, "Record payment");
  if (type === "ptp_created") {
    const day = n => new Date(new Date(l.date).getTime() + n * 864e5).toLocaleDateString("en-CA", { timeZone: IST });
    return dialog("Add promise to pay", () => h("div", { class: "field" }, h("label", { htmlFor: "promise" }, "Borrower will pay by"),
      h("input", { id: "promise", type: "date", min: day(1), max: day(13), value: day(2), required: true }),
      h("p", { class: "muted small" }, "Reminders pause until then.")), async () => { ev.promise_for = $("promise").value + "T18:00:00+05:30"; await send(); }, "Add promise");
  }
  const ask = {
    payment_received: ["Record full payment?", "This records " + rupees(balance) + " and closes the EMI due " + date(l.due_date) + ". It can’t be undone."],
    contact_opt_out: ["Stop all contact?", "No message of any kind will be sent to this borrower. It can’t be undone here."],
  }[type] || [EVENT[type] + "?", "Loan " + l.id + ", " + l.name + "."];
  return dialog(ask[0], () => h("p", {}, ask[1]), send, EVENT[type], type === "contact_opt_out");
}

function ruleForm(rule, loanIds) {
  const isDefault = rule && rule.id === "default";
  const r = rule || { name: "", days_before: [5], loan_ids: loanIds || [], enabled: true };
  const chosen = new Set(r.loan_ids);
  dialog(rule ? "Edit reminder rule" : "New reminder rule", () => {
    const count = h("span", { class: "muted small" }), list = h("div", { class: "picker" });
    const search = h("input", { type: "search", placeholder: "Find a loan or borrower", "aria-label": "Find a loan or borrower" });
    const draw = () => {
      const q = search.value.toLowerCase();
      const found = S.loans.filter(l => l.state !== "closed" && (l.id + " " + l.name).toLowerCase().includes(q));
      found.sort((a, b) => chosen.has(b.id) - chosen.has(a.id));
      list.replaceChildren(...found.slice(0, 60).map(l => h("label", {}, h("input", { type: "checkbox", checked: chosen.has(l.id), onchange: e => { e.target.checked ? chosen.add(l.id) : chosen.delete(l.id); note(); } }), l.id + " · " + l.name, h("span", { class: "muted small" }, "due " + date(l.due_date)))));
      if (found.length > 60) list.append(h("p", { class: "muted small" }, "Showing 60 of " + found.length + ". Search to narrow the list."));
      if (!found.length) list.append(h("p", { class: "muted small" }, "No loan matches."));
    };
    const note = () => { count.textContent = plural(chosen.size, "loan") + " chosen"; };
    search.oninput = draw; draw(); note();
    const pick = h("div", { class: "field", hidden: !chosen.size }, search, list, count);
    const scope = (value, text) => h("label", { class: "choice" }, h("input", { type: "radio", name: "scope", value, checked: (value === "some") === chosen.size > 0, onchange: () => { pick.hidden = value !== "some"; } }), text);
    return [
      h("div", { class: "field" }, h("label", { htmlFor: "rule-name" }, "Name"), h("input", { id: "rule-name", maxLength: 60, required: true, value: r.name, placeholder: "For example, High-value loans" })),
      h("fieldset", { class: "field plain" }, h("legend", {}, "Remind before the due date (up to 5)"), h("div", { class: "chips" },
        [15, 10, 7, 5, 4, 3, 2, 1, 0].concat(r.days_before.filter(d => ![15, 10, 7, 5, 4, 3, 2, 1, 0].includes(d))).map(d => h("label", {}, h("input", { type: "checkbox", name: "day", value: d, checked: r.days_before.includes(d) }), d === 0 ? "Due date" : plural(d, "day"))))),
      isDefault ? h("p", { class: "muted" }, "Applies to every loan that has no rule of its own.")
        : h("fieldset", { class: "field plain" }, h("legend", {}, "Applies to"), scope("all", "All loans"), scope("some", "Chosen loans only"), pick,
          h("p", { class: "muted small" }, "A rule for chosen loans replaces the all-loans rules for them, so nobody is reminded twice.")),
      h("label", { class: "choice" }, h("input", { id: "rule-on", type: "checkbox", checked: r.enabled }), "Rule is on"),
    ];
  }, async form => {
    const some = !isDefault && form.querySelector("[name=scope]:checked").value === "some";
    if (some && !chosen.size) throw new Error("Choose at least one loan, or apply the rule to all loans.");
    const days = [...form.querySelectorAll("[name=day]:checked")].map(x => Number(x.value));
    if (!days.length) throw new Error("Choose at least one reminder day.");
    const body = { name: $("rule-name").value, days_before: days, loan_ids: some ? [...chosen] : [], enabled: $("rule-on").checked };
    await api(rule ? "/rules/" + rule.id : "/rules", rule ? "PUT" : "POST", body);
    picked.clear();
    await refresh();
    toast(rule ? "Rule updated." : "Rule created. It applies from the next cycle.");
  }, rule ? "Save rule" : "Create rule");
}

/* ---------- shared pieces ---------- */
function journey(current, counts) {
  return h("div", { class: "journey" }, STAGES.filter(([k]) => !counts || counts[k] || k !== "disbursed").map(([k, name]) => {
    const on = counts ? counts[k] > 0 : k === current;
    const cls = "stage" + (on ? " on" : "") + (k === "early_dpd" ? " hot" : "");
    return counts
      ? h("button", { type: "button", class: cls, onclick: () => { Object.assign(filter, { q: "", state: k, page: 0 }); go("loans"); } }, h("i"), h("b", {}, String(counts[k] || 0)), h("span", {}, name))
      : h("div", { class: cls, ...(on ? { "aria-current": "step" } : {}) }, h("i"), h("span", {}, name));
  }));
}
const dueText = l => l.state === "closed" ? "" : l.days_left < 0 ? plural(-l.days_left, "day") + " late" : l.days_left === 0 ? "today" : "in " + plural(l.days_left, "day");
const nextText = l => NEXT[l.next] || l.next;
function reminderText(l) { return l.next_reminder ? [date(l.next_reminder), h("span", { class: "sub" }, l.reminder_rule)] : h("span", { class: "muted" }, "None"); }

const decisionItem = (d, withLoan) => h("li", {},
  h("div", { class: "row" }, h("span", {}, withLoan && [loanLink(d.loan_id), " "], h("b", {}, ACTION[d.action] || d.action), " ", outcomeBadge(d.outcome)), h("span", { class: "muted small" }, time(d.at))),
  h("span", {}, capital(d.reason)),
  d.rules && d.rules.length ? h("details", {}, h("summary", {}, plural(d.rules.length, "rule") + " checked"), h("ul", { class: "checks" }, d.rules.map(r => h("li", { class: r.passed ? "" : "no" }, (RULE[r.name] || r.name) + ": " + r.detail)))) : null);
const decisionList = (list, withLoan, none) => list.length ? h("ul", { class: "log" }, list.map(d => decisionItem(d, withLoan))) : empty(none);
const auditText = a => sentence(a.what).replace("->", "→");

function loanRows(list, none) {
  return table(["Loan", "Stage", "Next step", "EMI", "Due"], list.map(l => [[loanLink(l.id), h("span", { class: "sub" }, l.name)], stateBadge(l.state), nextText(l), rupees(l.emi_paise - (l.paid_paise || 0)), [date(l.due_date), h("span", { class: "sub" }, dueText(l))]]), none);
}

/* ---------- screens ---------- */
const screens = {
  overview() {
    const p = S.portfolio, need = S.loans.filter(l => l.escalate);
    const soon = S.loans.filter(l => l.next_reminder).sort((a, b) => a.next_reminder.localeCompare(b.next_reminder));
    const byDay = new Map();
    for (const l of soon) byDay.set(l.next_reminder, (byDay.get(l.next_reminder) || 0) + 1);
    return [
      head("Overview", plural(p.loans, "loan") + " after disbursal"),
      card("Loan journey", h("span", { class: "muted small" }, "Select a stage to see its loans"), journey(null, p.by_state)),
      stats([["Overdue now", rupees(p.overdue_paise)], ["Collected here", rupees(p.collected_paise)], ["Messages sent", p.messages.sent || 0], ["Waiting to retry", p.messages.pending || 0], ["Blocked by rules", p.messages.blocked || 0]]),
      h("div", { class: "two" },
        card("Needs a person", need.length ? badge(String(need.length), "warn") : null, loanRows(need, "Nothing is waiting for a person.")),
        card("Upcoming reminders", button("Manage rules", () => go("reminders"), "link"),
          table(["Date", "Loans to remind"], [...byDay].slice(0, 7).map(([d, n]) => [date(d), n]), "No reminders are planned. Check that a reminder rule is on."))),
      card("Latest decisions", button("See all", () => go("compliance"), "link"), decisionList(S.decisions.slice(0, 6), true, "No decisions yet. Run a cycle to see what the rules allow.")),
    ];
  },
  loans() {
    const hold = h("div");
    const states = STAGES.filter(([k]) => S.portfolio.by_state[k]);
    if (filter.state && !S.portfolio.by_state[filter.state]) filter.state = "";
    const draw = () => {
      const q = filter.q.toLowerCase();
      const list = S.loans.filter(l => (!filter.state || l.state === filter.state) && (l.id + " " + l.name).toLowerCase().includes(q));
      const key = { id: l => l.id, emi: l => l.emi_paise, due: l => l.days_left }[filter.sort];
      list.sort((a, b) => (key(a) > key(b) ? 1 : key(a) < key(b) ? -1 : 0) * (filter.desc ? -1 : 1));
      const pages = Math.max(1, Math.ceil(list.length / PAGE));
      filter.page = Math.min(filter.page, pages - 1);
      const rows = list.slice(filter.page * PAGE, (filter.page + 1) * PAGE);
      const sort = (k, name) => h("th", { scope: "col", "aria-sort": filter.sort === k ? (filter.desc ? "descending" : "ascending") : "none" }, button(name + (filter.sort === k ? (filter.desc ? " ↓" : " ↑") : ""), () => { filter.desc = filter.sort === k && !filter.desc; filter.sort = k; draw(); }));
      const all = list.length > 0 && list.every(l => picked.has(l.id));
      const allBox = h("input", { type: "checkbox", checked: all, indeterminate: !all && list.some(l => picked.has(l.id)), "aria-label": "Select all " + list.length + " matching loans", onchange: e => { for (const l of list) e.target.checked ? picked.add(l.id) : picked.delete(l.id); draw(); bulkBar(); } });
      hold.replaceChildren(list.length ? h("div", { class: "scroll" }, h("table", {},
        h("thead", {}, h("tr", {}, canWrite() && h("th", {}, allBox), sort("id", "Loan"), h("th", {}, "Stage"), h("th", {}, "Next step"), sort("emi", "EMI"), sort("due", "Due"), h("th", {}, "Next reminder"))),
        h("tbody", {}, rows.map(l => {
          const tr = h("tr", { class: picked.has(l.id) ? "sel" : "" }, canWrite() && h("td", {}, h("input", { type: "checkbox", checked: picked.has(l.id), "aria-label": "Select " + l.id, onchange: e => { e.target.checked ? picked.add(l.id) : picked.delete(l.id); draw(); bulkBar(); } })),
            h("td", {}, loanLink(l.id), h("span", { class: "sub" }, l.name)), h("td", {}, stateBadge(l.state)), h("td", {}, nextText(l)), h("td", {}, rupees(l.emi_paise)),
            h("td", { class: "nowrap" }, l.state === "closed" ? "None" : date(l.due_date), h("span", { class: "sub" }, dueText(l))), h("td", { class: "nowrap" }, reminderText(l)));
          return tr;
        })))) : empty("No loans match. Clear the search or choose another stage."),
        h("div", { class: "pager" }, h("span", {}, plural(list.length, "loan")), h("span", { class: "actions" },
          h("button", { type: "button", disabled: filter.page === 0, onclick: () => { filter.page--; draw(); } }, "Previous"), h("span", {}, "Page " + (filter.page + 1) + " of " + pages),
          h("button", { type: "button", disabled: filter.page >= pages - 1, onclick: () => { filter.page++; draw(); } }, "Next"))));
    };
    const search = h("input", { type: "search", placeholder: "Search loan or borrower", "aria-label": "Search loan or borrower", value: filter.q, oninput: e => { filter.q = e.target.value; filter.page = 0; draw(); } });
    const pickState = h("select", { "aria-label": "Stage", onchange: e => { filter.state = e.target.value; filter.page = 0; draw(); } }, h("option", { value: "" }, "All stages"), states.map(([k, n]) => h("option", { value: k, selected: filter.state === k }, n + " (" + S.portfolio.by_state[k] + ")")));
    draw();
    return [head("Loans", canWrite() ? "Tick loans to act on several at once." : null), h("section", { class: "card" }, h("div", { class: "tools" }, search, pickState), hold)];
  },
  async loan() {
    const { loan: l, decisions, messages, audit, allowed_events: allowed } = await api("/loans/" + encodeURIComponent(loanId));
    const own = S.rules.filter(r => r.loan_ids.includes(l.id));
    const ahead = l.days_ahead > 0;
    return [
      h("div", {}, button("← All loans", () => go("loans"), "link")),
      head(l.id + " · " + l.name, [stateBadge(l.state), " Next step: " + nextText(l) + "."],
        h("div", { class: "actions loan-actions" }, canWrite() && button("Run cycle", () => act("run", [l.id]), "primary"),
          isAdmin() && S.demo && button("Next day", () => act("next_day", [l.id])),
          isAdmin() && button("Send statement notice", () => act("statement", [l.id])),
          button("View statement", async () => { try { const s = await api("/loans/" + encodeURIComponent(l.id) + "/statement"); dialog("Statement for " + l.id, () => h("pre", {}, s)); } catch (e) { if (e.message) toast(e.message, true); } }))),
      ahead && h("p", { class: "notice" }, "This loan’s demo date is " + date(l.date) + ", " + plural(l.days_ahead, "day") + " ahead of the other loans."),
      l.escalate && h("p", { class: "notice" }, "Needs a person: " + l.escalate + "."),
      h("section", { class: "card" }, journey(l.state)),
      stats([["EMI", rupees(l.emi_paise)], ["Balance on this EMI", l.state === "closed" ? "None" : rupees(l.emi_paise - (l.paid_paise || 0))], ["Due date" + (dueText(l) ? " · " + dueText(l) : ""), l.state === "closed" ? "None" : date(l.due_date)], ["EMIs left", l.remaining_emis], ["Collected here", rupees(l.collected_paise)]]),
      h("div", { class: "two" },
        card("Record an event", null, h("div", { class: "pad actions" }, !canWrite() ? h("p", { class: "muted" }, "Your role can view only.") : allowed.length ? allowed.map(t => button(EVENT[t] || t, () => sendEvent(l, t), t === "contact_opt_out" ? "danger" : "")) : h("p", { class: "muted" }, "No event can be recorded now."))),
        card("Due-date reminder", isAdmin() && l.state !== "closed" ? button(own.length ? "Edit its rule" : "Set a rule for this loan", () => own.length ? ruleForm(own[0]) : ruleForm(null, [l.id]), "link") : null,
          h("div", { class: "pad" }, l.next_reminder ? [h("b", {}, "Next on " + date(l.next_reminder)), h("p", { class: "muted" }, "From rule: " + l.reminder_rule)] : h("p", { class: "muted" }, "No reminder is planned for this EMI.")))),
      h("div", { class: "two" },
        card("Decisions", null, decisionList(decisions, false, "No decisions yet for this loan.")),
        card("Messages", null, messages.length ? h("ul", { class: "log" }, messages.map(m => h("li", {}, h("div", { class: "row" }, h("span", {}, h("b", {}, ACTION[m.action] || m.action), " ", outcomeBadge(m.status)), h("span", { class: "muted small" }, time(m.at))), h("span", {}, m.text), m.note && h("span", { class: "muted small" }, capital(m.note))))) : empty("No messages yet for this loan."))),
      card("Activity", null, table(["Time", "By", "What happened"], audit.map(a => [h("span", { class: "nowrap" }, time(a.at)), a.actor, auditText(a)]), "No activity yet for this loan.")),
    ];
  },
  reminders() {
    const cover = r => S.loans.filter(l => l.state !== "closed" && (r.loan_ids.length ? r.loan_ids.includes(l.id) : !S.rules.some(o => o.enabled && o.loan_ids.includes(l.id)))).length;
    const dayName = d => d === 0 ? "On the due date" : plural(d, "day") + " before";
    return [
      head("Reminder rules", "When borrowers are told an EMI is coming up.", isAdmin() && button("New rule", () => ruleForm(), "primary")),
      !S.rules.some(r => r.enabled) && h("p", { class: "notice" }, "Every rule is off, so no due-date reminders will be sent."),
      h("section", { class: "card" }, S.rules.map(r => h("div", { class: "rule" + (r.enabled ? "" : " offed") },
        h("div", {}, h("b", {}, r.name), " ", badge(r.enabled ? "On" : "Off", r.enabled ? "ok" : ""),
          h("p", { class: "muted" }, (r.loan_ids.length ? "Chosen loans" : "All loans without their own rule") + " · covers " + plural(cover(r), "open loan")),
          h("div", { class: "days" }, r.days_before.map(d => badge(dayName(d), "info")))),
        isAdmin() && h("div", { class: "actions" }, button("Edit", () => ruleForm(r)),
          button(r.enabled ? "Turn off" : "Turn on", async () => { try { await api("/rules/" + r.id, "PUT", { name: r.name, days_before: r.days_before, loan_ids: r.loan_ids, enabled: !r.enabled }); await refresh(); toast(r.name + (r.enabled ? " is off." : " is on.")); } catch (e) { if (e.message) toast(e.message, true); } }),
          r.id !== "default" && button("Delete", async () => { if (await confirmBox("Delete “" + r.name + "”?", "Its loans go back to the all-loans rules.", "Delete rule", true)) { try { await api("/rules/" + r.id, "DELETE"); await refresh(); toast("Rule deleted."); } catch (e) { if (e.message) toast(e.message, true); } } }, "danger"))))),
      h("p", { class: "muted" }, "Reminders go out when a cycle runs. They still have to pass contact hours, limits, disputes and opt-outs."),
    ];
  },
  collections() {
    const of = s => S.loans.filter(l => l.state === s);
    return [head("Collections", rupees(S.portfolio.overdue_paise) + " overdue"),
      card("Needs a person", null, loanRows(S.loans.filter(l => l.escalate), "Nothing is waiting for a person.")),
      card("Promised to pay", null, table(["Loan", "Balance", "Promised by"], of("ptp_active").map(l => [[loanLink(l.id), h("span", { class: "sub" }, l.name)], rupees(l.emi_paise - (l.paid_paise || 0)), date(l.promise_for)]), "No open promises.")),
      card("Overdue", null, loanRows(of("early_dpd"), "No overdue loans."))];
  },
  compliance() {
    const b = Object.entries(S.portfolio.blocked).sort((x, y) => y[1] - x[1]);
    return [head("Compliance", "Every message is checked just before it is sent."),
      card("Blocked now", null, table(["Rule", "Messages held back"], b.map(([k, n]) => [RULE[k] || k, n]), "Nothing is blocked. Run a cycle to check what is due.")),
      card("Decisions", h("span", { class: "muted small" }, "Latest 100"), decisionList(S.decisions, true, "No decisions yet. Run a cycle to see them."))];
  },
  audit() {
    return [head("Audit trail", "The latest 100 entries, newest first."), h("section", { class: "card" }, table(["Time", "Loan", "By", "What happened"], S.audit.map(a => [h("span", { class: "nowrap" }, time(a.at)), loanLink(a.loan_id), a.actor, auditText(a)]), "No activity yet."))];
  },
};
const NAV = [["overview", "Overview"], ["loans", "Loans"], ["reminders", "Reminder rules"], ["collections", "Collections"], ["compliance", "Compliance"], ["audit", "Audit trail"]];

function bulkBar() {
  const bar = $("bulk");
  bar.hidden = !(S && view === "loans" && canWrite() && picked.size);
  if (bar.hidden) return;
  const ids = [...picked];
  bar.replaceChildren(...[h("b", {}, plural(ids.length, "loan") + " selected"),
    button("Run cycle", () => act("run", ids)),
    isAdmin() && S.demo && button("Next day", () => act("next_day", ids)),
    isAdmin() && button("Send statement notice", () => act("statement", ids)),
    isAdmin() && button("Set reminder rule", () => ruleForm(null, ids)),
    button("Clear", () => { picked.clear(); render(); })].filter(Boolean));
}

let turn = 0;
async function render() {
  const mine = ++turn;
  let parts;
  try { parts = await screens[view](); } catch (e) { if (!S) return; parts = [empty(e.message)]; }
  if (mine !== turn || !S) return; // a newer screen was opened meanwhile
  const waiting = S.loans.filter(l => l.escalate).length;
  $("nav").replaceChildren(...NAV.map(([k, name]) => h("button", { type: "button", onclick: () => go(k), ...(k === view || (view === "loan" && k === "loans") ? { "aria-current": "page" } : {}) }, name, k === "collections" && waiting ? h("span", { class: "n", "aria-label": waiting + " need a person" }, String(waiting)) : null)));
  $("view").replaceChildren(...parts.filter(Boolean));
  bulkBar();
}

function menu(open) { $("side").classList.toggle("open", open); $("menu").setAttribute("aria-expanded", open); }
function go(where) { if (location.hash === "#" + where) route(); else location.hash = where; }
async function route() {
  const [name, id] = location.hash.slice(1).split("/");
  view = Object.hasOwn(screens, name) && (name !== "loan" || id) ? name : "overview";
  loanId = decodeURIComponent(id || "");
  menu(false);
  if (S) { await render(); window.scrollTo(0, 0); }
}
addEventListener("hashchange", route);
$("menu").onclick = () => menu(!$("side").classList.contains("open"));
document.addEventListener("click", e => { if ($("side").classList.contains("open") && !$("side").contains(e.target) && e.target !== $("menu")) menu(false); });
$("signout").onclick = () => signOut();
$("login-form").onsubmit = async e => {
  e.preventDefault();
  token = $("token").value.trim(); $("token").value = ""; $("login-error").textContent = "";
  try { await refresh(); } catch (x) { if (x.message) $("login-error").textContent = x.message; }
};
route();
if (token) refresh().catch(x => { if (x.message) $("login-error").textContent = x.message; });
