import { Events } from "/wails/runtime.js";
import { $, agentStates, bridge, displayDate, escape, priorities, taskStates, statusTag, enableStatusHelp } from "./shared.js";

enableStatusHelp();

let fetching = false;
let lastLayout = "";
let hovering = false;
let expanded = false;
let opacity = 85;
let savingOpacity = false;
let pendingOpacity;
let resumeSwitch;
const slider = $("widget-opacity");

function showOpacity(value) {
  slider.value = value;
  $("opacity-value").value = value + "%";
  document.querySelector(".widget main").style.setProperty("--widget-alpha", value / 100);
}

async function saveOpacity() {
  pendingOpacity = Number(slider.value);
  if (savingOpacity) return;
  savingOpacity = true;
  try {
    while (pendingOpacity !== undefined) {
      const value = pendingOpacity;
      pendingOpacity = undefined;
      await bridge("Execute", { action: "widget_opacity", settings: { widgetOpacity: value } });
      opacity = value;
    }
  } catch (error) {
    pendingOpacity = undefined;
    showOpacity(opacity);
    setText("error", error.message ?? String(error));
  } finally {
    savingOpacity = false;
  }
}

function setExpanded(value) {
  if (expanded === value) return;
  expanded = value;
  $("widget-details").hidden = !value;
  const toggle = $("toggle-details");
  toggle.setAttribute("aria-expanded", String(value));
  toggle.title = value ? "收起任务详情" : "展开任务详情";
  if (value) $("widget-details").scrollTop = 0;
  void bridge("SetWidgetExpanded", value).catch((error) => setText("error", error.message ?? String(error)));
}

function setText(id, value) {
  const element = $(id);
  if (element.textContent !== value) element.textContent = value;
  element.hidden = !value;
}

function render(home) {
  const tasks = new Map(home.tasks.map((task) => [task.id, task]));
  const current = tasks.get(home.activeId);
  const resumable = home.readyToResume.map((id) => tasks.get(id));
  const followUps = [...new Set([...home.queue.waiting, ...home.queue.blocked])]
    .map((id) => tasks.get(id)).filter((task) => task.status === "waiting" || task.status === "blocked");
  const showAIProgress = !home.settings.hideAIProgress;
  const agentTasks = home.tasks.filter((task) => task.status !== "done" && task.agents?.length);
  const visibleAgentStatuses = showAIProgress ? ["blocked", "review", "running"] : ["blocked"];
  const agentCount = (status) => agentTasks.reduce((count, task) => count + task.agents.filter((agent) => agent.status === status).length, 0);
  const due = new Set(home.dueFollowUps);
  const resting = home.clock.breakUntil > home.now;
  const readyToReturn = home.clock.breakUntil && !resting;
  const summary = [
    resting ? "休息中" : readyToReturn ? "休息结束" : statusTag("专注中", "专注中 " + Number(Boolean(current))),
    showAIProgress && statusTag("AI 执行中", "AI 执行中 " + agentCount("running")),
    resumable.length && statusTag("待继续", "待继续 " + resumable.length),
    ...["waiting", "blocked"].map((status) => {
      const count = followUps.filter((task) => task.status === status).length;
      return count && statusTag(taskStates[status], taskStates[status] + " " + count);
    }),
    due.size && statusTag("跟进已到期", "到期 " + due.size),
    agentCount("blocked") > 0 && statusTag(agentStates.blocked, agentStates.blocked + " " + agentCount("blocked")),
    showAIProgress && statusTag(agentStates.review, agentStates.review + " " + agentCount("review")),
  ].filter(Boolean).join(" ");
  if ($("widget-summary").dataset.layout !== summary) {
    $("widget-summary").dataset.layout = summary;
    $("widget-summary").innerHTML = summary;
  }
  setText("active-label", current ? "正在执行" : resting ? "正在休息" : readyToReturn ? "休息结束" : "当前没有执行中的任务");
  setText("active-title", current?.title ?? "");
  setText("active-detail", current ? [
    tasks.get(current.parentId)?.title,
    "优先级 · " + priorities[current.priority],
  ].filter(Boolean).join(" · ") : resting ? "休息至 " + displayDate(home.clock.breakUntil) : "");
  setText("waiting-count", due.size ? due.size + " 项到期 · 共 " + followUps.length + " 项" : followUps.length + " 项");
  $("waiting-count").classList.toggle("hot", due.size > 0);
  $("waiting-empty").hidden = followUps.length > 0;
  $("waiting-list").hidden = followUps.length === 0;
  $("resume-panel").hidden = resumable.length === 0;
  if (resumeSwitch && (!home.readyToResume.includes(resumeSwitch.id) || resumeSwitch.activeId !== home.activeId || home.clock.breakUntil)) {
    clearResumeSwitch();
  }
  const layout = JSON.stringify([resumable, followUps, home.dueFollowUps, agentTasks, home.clock.breakUntil, showAIProgress]);
  if (layout === lastLayout) return;
  lastLayout = layout;
  $("resume-list").innerHTML = resumable.map((task) =>
    '<li class="resume-task"><div><strong>' + escape(task.title) + "</strong><p>" + statusTag("待继续") + " · " + priorities[task.priority] + "</p>" +
    (task.resume ? "<p>续做 · " + escape(task.resume) + "</p>" : "") + '</div><button type="button" class="button secondary" data-resume="' +
    task.id + '"' + (home.clock.breakUntil ? ' disabled title="请先结束休息"' : "") + ">继续</button></li>"
  ).join("");
  $("waiting-list").innerHTML = followUps.map((task) =>
    "<li><strong>" + escape(task.title) + "</strong><p>" + statusTag(taskStates[task.status]) + " · " + priorities[task.priority] + "</p>" +
    (task.reason ? "<p>" + escape(task.reason) + "</p>" : "") +
    (task.followUp ? '<p class="' + (due.has(task.id) ? "overdue" : "") + '">' +
      (due.has(task.id) ? "跟进已到期 · " : "跟进 · ") + displayDate(task.followUp) + "</p>" : "") +
    "</li>"
  ).join("");
  $("agent-list").innerHTML = visibleAgentStatuses.flatMap((status) => agentTasks.flatMap((task) =>
    (task.agents ?? []).filter((agent) => agent.status === status).map((agent) =>
      "<li><strong>" + escape(task.title) + "</strong>" + agentLine(task, agent) + "</li>"
    )
  )).join("");
  $("agent-panel").hidden = !$("agent-list").children.length;
}

function clearResumeSwitch() {
  resumeSwitch = undefined;
  $("resume-switch").reset();
  $("resume-switch").hidden = true;
}

async function startResumedTask(id, activeId, note) {
  await bridge("Execute", { action: "start", id, activeId, note });
  clearResumeSwitch();
  setText("error", "");
  await refresh();
}

function agentLine(task, agent) {
  return "<p>" + statusTag(agentStates[agent.status]) + " · " + escape(agent.name + " · " + agent.step) + "</p>" +
    (agent.detail ? "<p>" + escape(agent.detail) + "</p>" : "") +
    (agent.url ? '<button type="button" class="button subtle" data-task="' + task.id + '" data-agent="' + agent.id + '">打开会话 ↗</button>' : "");
}

async function refresh() {
  if (fetching) return;
  fetching = true;
  try {
    const home = await bridge("Home");
    render(home);
    if (!savingOpacity && !slider.matches(":active")) {
      opacity = home.settings.widgetOpacity;
      showOpacity(opacity);
    }
    slider.disabled = false;
  } catch (error) {
    setText("error", "读取任务失败。 " + (error.message ?? error));
  } finally {
    fetching = false;
  }
}

slider.addEventListener("input", () => showOpacity(slider.value));
slider.addEventListener("change", saveOpacity);
$("toggle-details").onclick = () => setExpanded(!expanded);
document.documentElement.addEventListener("pointerenter", () => {
  hovering = true;
  setExpanded(true);
});
document.documentElement.addEventListener("pointerleave", () => {
  hovering = false;
  if (!document.activeElement?.matches(":focus-visible")) setExpanded(false);
});
document.addEventListener("focusout", () => {
  queueMicrotask(() => {
    if (!hovering && !document.activeElement?.matches(":focus-visible")) setExpanded(false);
  });
});
window.addEventListener("blur", () => {
  if (!hovering) setExpanded(false);
});
document.addEventListener("contextmenu", async (event) => {
  event.preventDefault();
  try {
    await bridge("HideWidget");
  } catch (error) {
    setText("error", error.message ?? String(error));
  }
});
Events.On("widget:hidden", () => {
  hovering = false;
  clearResumeSwitch();
  document.activeElement?.blur();
  setExpanded(false);
});

$("resume-list").onclick = async (event) => {
  const button = event.target.closest("[data-resume]");
  if (!button) return;
  try {
    const home = await bridge("Home");
    const id = Number(button.dataset.resume);
    if (!home.readyToResume.includes(id)) {
      render(home);
      return;
    }
    const current = home.tasks.find((task) => task.id === home.activeId);
    if (current) {
      const next = home.tasks.find((task) => task.id === id);
      resumeSwitch = { id, activeId: current.id };
      $("resume-switch-label").textContent = "暂停「" + current.title + "」，继续「" + next.title + "」？";
      $("resume-switch").elements.note.value = current.resume;
      $("resume-switch").hidden = false;
      $("resume-switch").elements.note.focus();
    } else {
      await startResumedTask(id, home.activeId);
    }
  } catch (error) {
    setText("error", error.message ?? String(error));
  }
};
$("resume-cancel").onclick = clearResumeSwitch;
$("resume-switch").onsubmit = async (event) => {
  event.preventDefault();
  if (!resumeSwitch) return;
  try {
    await startResumedTask(resumeSwitch.id, resumeSwitch.activeId, event.target.elements.note.value);
  } catch (error) {
    setText("error", error.message ?? String(error));
  }
};

$("open-queue").onclick = async () => {
  try {
    await bridge("OpenQueue");
  } catch (error) {
    setText("error", error.message ?? String(error));
  }
};
document.addEventListener("click", async (event) => {
  const button = event.target.closest("[data-agent]");
  if (!button) return;
  try {
    await bridge("OpenAgent", Number(button.dataset.task), Number(button.dataset.agent));
  } catch (error) {
    setText("error", error.message ?? String(error));
  }
});
document.addEventListener("visibilitychange", () => {
  if (!document.hidden) void refresh();
});
window.addEventListener("focus", refresh);
void refresh();
setInterval(() => {
  if (!document.hidden) void refresh();
}, 1000);
