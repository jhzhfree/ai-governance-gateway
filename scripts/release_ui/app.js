"use strict";
const el = (id) => document.getElementById(id);
const can = (role) => user?.roles.includes(role);
const time = (seconds) => new Date(seconds * 1000).toLocaleString("zh-CN");
const labels = {
  approve: "审批",
  execute: "执行",
  drain: "摘流",
  restore: "放流",
  activate: "激活",
  observe: "复核",
  accept: "验收",
  accepted: "已验收",
  pending: "节点待确认",
  observing: "观察中",
  unconfirmed: "尚未确认",
  interrupted: "异常中断",
};
let user,
  local,
  current,
  generation = 0,
  timer,
  writing = false;
function row(parent, text, tag = "p") {
  const line = document.createElement(tag);
  line.textContent = text;
  el(parent).append(line);
}
async function api(path, body) {
  const response = await fetch(path, {
    method: body ? "POST" : "GET",
    headers: { "Content-Type": "application/json" },
    body: body ? JSON.stringify(body) : undefined,
    redirect: "error",
    cache: "no-store",
  });
  if (!response.ok)
    throw Error(
      {
        400: "请核对计划、审批与执行条件",
        403: "证书权限不足",
        404: "未找到工单或制品",
        409: "控制机忙或执行中断，请先查询",
      }[response.status] || "请求失败",
    );
  return response.json();
}
function controls() {
  for (const op of ["approve", "execute", "submit"]) el(op).hidden = true;
  el("lookup").disabled = !can("read") || writing;
  el("file").disabled = el("change").disabled = writing || !user;
  if (writing || !local) return;
  const { plan, fingerprint } = local;
  if (!current) {
    el("submit").hidden = !(can("request") && user.id === plan.requester);
    return;
  }
  const { order, snapshot } = current;
  if (
    order.fingerprint !== fingerprint ||
    (snapshot && snapshot.fingerprint !== fingerprint)
  ) {
    el("message").textContent = "本地计划与工单指纹不匹配，已禁止操作。";
    return;
  }
  const stage = snapshot ? "promote" : "canary";
  if (
    snapshot &&
    (snapshot.status !== "observing" || snapshot.ready_at > Date.now() / 1000)
  )
    return;
  const last = order.history.at(-1);
  if (last?.outcome === "unconfirmed") return;
  const approved =
    last?.action === "approve" &&
    last.stage === stage &&
    last.expires > Date.now() / 1000;
  el("approve").hidden =
    approved || !can("approve") || user.id === plan.requester;
  el("execute").hidden = !approved || !can("execute");
  for (const op of ["approve", "execute"])
    el(op).textContent = labels[op] + (snapshot ? "扩大发布" : "灰度发布");
}
function reset() {
  generation++;
  clearTimeout(timer);
  current = local = null;
  el("live").hidden = true;
  el("plan").replaceChildren();
  el("message").textContent = "";
  controls();
}
function showPlan(p) {
  el("plan").replaceChildren();
  row(
    "plan",
    p.change +
      " · " +
      p.environment +
      " · 申请人 " +
      p.requester +
      " · 观察 " +
      p.soak_seconds +
      " 秒",
  );
  row("plan", "灰度及后续节点顺序　" + p.nodes.join(" → "));
  row("plan", "SHA-256　" + p.sha256);
}
function render({ order, snapshot: s }) {
  if (!local) showPlan(order.plan);
  el("live").hidden = false;
  const last = order.history.at(-1);
  el("state").textContent =
    (s ? labels[s.status] : "已提交") +
    " · " +
    new Date().toLocaleTimeString("zh-CN") +
    " 更新";
  el("notice").textContent =
    s?.status === "pending" ||
    ["interrupted", "unconfirmed"].includes(last?.outcome)
      ? "请核对最后动作、流量和远端回执。切勿重复执行。必要时按手册第 125 章恢复。"
      : s?.status === "observing"
        ? "最早扩大时间 " + time(s.ready_at)
        : "";
  for (const id of ["nodes", "events", "history"]) el(id).replaceChildren();
  for (const node of order.plan.nodes) {
    const event = s?.events.findLast((e) => e.node === node);
    row(
      "nodes",
      node +
        " · " +
        (s?.status === "pending" && s.node === node
          ? labels[s.action] + " 待核实"
          : event
            ? labels[event.action] + " 已回执"
            : "等待中"),
      "article",
    );
  }
  row(
    "history",
    time(order.submitted) + " · " + order.plan.requester + " 提交",
  );
  for (const e of order.history)
    row(
      "history",
      [
        time(e.at),
        e.actor,
        e.stage === "canary" ? "灰度" : "扩大发布",
        labels[e.action],
        e.expires ? "有效至 " + time(e.expires) : labels[e.outcome],
      ].join(" · "),
    );
  for (const e of s?.events || [])
    row(
      "events",
      [time(e.at), e.node ?? e.approver, labels[e.action], e.evidence].join(
        " · ",
      ),
    );
}
async function refresh() {
  clearTimeout(timer);
  const id = el("change").value;
  const token = ++generation;
  try {
    if (!/^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,95}$/.test(id))
      throw Error("请输入有效变更号");
    const result = await api("/status/" + id);
    if (token !== generation) return;
    current = result;
    render(result);
    controls();
    if (result.snapshot?.status !== "accepted")
      timer = setTimeout(refresh, 5000);
  } catch (err) {
    if (token !== generation) return;
    current = null;
    el("live").hidden = true;
    el("message").textContent = err.message;
    controls();
  }
}
el("change").oninput = () => {
  reset();
  el("file").value = "";
};
el("lookup").onclick = () => {
  el("message").textContent = "";
  refresh();
};
el("file").onchange = async () => {
  reset();
  const token = generation;
  const file = el("file").files[0];
  if (!file) return;
  try {
    if (file.size > 65536) throw Error();
    const plan = JSON.parse(await file.text());
    const bytes = new TextEncoder().encode(
      JSON.stringify(plan, Object.keys(plan).sort()),
    );
    const hash = await crypto.subtle.digest("SHA-256", bytes);
    if (token !== generation) return;
    if (
      !Array.isArray(plan.nodes) ||
      !plan.nodes.every((n) => typeof n === "string") ||
      !["change", "requester", "environment", "sha256"].every(
        (k) => typeof plan[k] === "string",
      )
    )
      throw Error();
    showPlan(plan);
    local = {
      plan,
      fingerprint: Array.from(new Uint8Array(hash), (v) =>
        v.toString(16).padStart(2, "0"),
      ).join(""),
    };
    el("change").value = plan.change;
    controls();
    if (can("read") && (!can("request") || plan.requester !== user.id))
      refresh();
  } catch {
    if (token === generation) el("message").textContent = "无法读取计划 JSON";
  }
};
for (const op of ["submit", "approve", "execute"])
  el(op).onclick = async () => {
    if (writing || el(op).hidden || !local) return;
    const { plan, fingerprint } = local;
    if (!/^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,95}$/.test(plan.change)) return;
    const stage = current?.snapshot ? "promote" : "canary";
    if (
      !confirm(
        user.id +
          " · " +
          el(op).textContent +
          "\n" +
          plan.change +
          " / " +
          plan.environment +
          "\n制品 " +
          plan.sha256,
      )
    )
      return;
    writing = true;
    clearTimeout(timer);
    generation++;
    if (op === "execute") timer = setTimeout(refresh, 5000);
    controls();
    el("message").textContent = "等待控制机回执…";
    try {
      await api(
        "/" + op + "/" + plan.change,
        op === "submit" ? plan : { stage, fingerprint },
      );
      el("message").textContent = "控制机已确认操作。";
    } catch (err) {
      el("message").textContent = err.message + "，请核对状态再操作。";
    } finally {
      writing = false;
      if (can("read")) await refresh();
      else {
        reset();
        el("file").value = "";
        el("message").textContent = "请由具备读取权限的人员核实结果。";
      }
      controls();
    }
  };
controls();
api("/identity")
  .then((data) => {
    user = data;
    el("identity").textContent = user.id + " · " + user.roles.join(" / ");
    controls();
  })
  .catch(() => (el("identity").textContent = "无法确认身份"));
