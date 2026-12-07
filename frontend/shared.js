import { Call } from "/wails/runtime.js";

export const $ = (id) => document.getElementById(id);
export const escape = (value) => String(value ?? "").replace(/[&<>"']/g, (char) => ({
  "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
})[char]);
export const bridge = (method, ...args) => Call.ByName("main.Desktop." + method, ...args);

export const priorities = { p0: "P0", p1: "P1", p2: "P2", p3: "P3", p4: "P4", p5: "P5", p6: "P6" };
export const agentStates = { running: "AI 执行中", blocked: "AI 卡住", review: "待验收", accepted: "已验收" };
export const taskStates = { ready: "可做", active: "专注中", paused: "已暂停", waiting: "等待中", blocked: "卡住", done: "已完成" };
export const onHold = (task) => task?.status === "waiting" || task?.status === "blocked";
export const waiting = (home, tasks) => [...new Set([...home.queue.waiting, ...home.queue.blocked])]
  .map((id) => tasks.get(id)).filter(onHold);

const statusHelp = {
  "可做": "任务可以开始。",
  "专注中": "你已开始执行，正在累计专注时间。",
  "已暂停": "任务已暂停，可以手动继续。",
  "被打断": "你确认切换到了更高优先级的任务。",
  "等待中": "正在等回复、约定时间或其他明确条件。",
  "卡住": "需要采取行动才能推进任务。",
  "待继续": "任务已恢复可做，点继续后开始计时。",
  "AI 执行中": "AI 正在处理此步骤，可与其他步骤并行。",
  "等待 AI 步骤": "任务还有待处理或待验收的 AI 步骤。",
  "AI 卡住": "此 AI 步骤需要处理，其他步骤可以继续。",
  "待验收": "AI 已交付结果，等待你确认。",
  "已验收": "你已确认此 AI 步骤的结果。",
  "已完成": "整项任务已完成。",
  "进行中": "你正在专注于这项主任务下的一个子任务。",
  "已开始": "这组任务已经推进过，当前没有专注其中的子任务。",
  "剩余子任务均在等待": "所有未完成的子任务都有明确的等待条件。",
  "剩余子任务有阻塞": "所有未完成的子任务都在等待或卡住，至少有一项需要处理。",
  "子任务已全部完成": "所有子任务均已完成，可以确认主任务成果。",
  "跟进已到期": "已到提醒时间，任务仍需手动解除等待或卡住。",
  "主任务等待中": "主任务解除等待后，此子任务才可开始。",
  "主任务卡住": "主任务解除卡住后，此子任务才可开始。",
  "未到开始日期": "到达计划开始日期后可以执行。",
};

export function statusTag(status, label = status) {
  return '<span class="tag status-tag" tabindex="0" data-status-help="' + escape(statusHelp[status]) +
    '" aria-label="' + escape(label + "。" + statusHelp[status]) + '">' + escape(label) + '</span>';
}

export function enableStatusHelp() {
  const tooltip = document.createElement("div");
  tooltip.className = "status-tooltip";
  tooltip.setAttribute("aria-hidden", "true");
  tooltip.hidden = true;
  document.body.append(tooltip);
  let target;
  function show(element) {
    if (!element) return;
    target = element;
    tooltip.textContent = element.dataset.statusHelp;
    tooltip.hidden = false;
    const anchor = element.getBoundingClientRect();
    const left = Math.max(4, Math.min(anchor.left, innerWidth - tooltip.offsetWidth - 4));
    const below = anchor.bottom + 4;
    const top = below + tooltip.offsetHeight <= innerHeight ? below : Math.max(4, anchor.top - tooltip.offsetHeight - 4);
    tooltip.style.left = left + "px";
    tooltip.style.top = top + "px";
  }
  function hide() {
    tooltip.hidden = true;
    target = undefined;
  }
  document.addEventListener("pointerover", (event) => show(event.target.closest("[data-status-help]")));
  document.addEventListener("pointerout", (event) => {
    if (event.target === target && document.activeElement !== target) hide();
  });
  document.addEventListener("focusin", (event) => show(event.target.closest("[data-status-help]")));
  document.addEventListener("focusout", (event) => { if (event.target === target) hide(); });
  document.addEventListener("keydown", (event) => { if (event.key === "Escape") hide(); });
  document.addEventListener("scroll", hide, true);
  window.addEventListener("blur", hide);
  new MutationObserver(() => { if (target && !target.isConnected) hide(); })
    .observe(document.body, { childList: true, subtree: true });
}

const dateFormat = new Intl.DateTimeFormat("zh-CN", {
  month: "short", day: "numeric", hour: "2-digit", minute: "2-digit",
});

export function displayDate(value) {
  return dateFormat.format(value);
}
