import { Browser, Events } from "/wails/runtime.js";
import { $, escape, bridge, priorities, waiting, displayDate, agentStates, taskStates as states, onHold, statusTag, enableStatusHelp } from "./shared.js";
const views = { today: "今天", all: "全部任务", waiting: "待跟进", queue: "任务队列" };
const groupStates = {
  in_progress: "进行中",
  started: "已开始",
  children_waiting: "剩余子任务均在等待",
  children_blocked: "剩余子任务有阻塞",
  children_complete: "子任务已全部完成",
};
enableStatusHelp();

let home;
let tasks = new Map();
let view = "today";
let lastLayout = "";
let submitDialog;
let busy = false;
let fetching = false;
let quickDraft = "";
const filters = { time: "", date: "", status: "", tag: "" };

const active = () => tasks.get(home.activeId);
const children = (task) => home.tasks.filter((child) => child.parentId === task.id);
const dates = (task) => task.start ? task : tasks.get(task.parentId) ?? task;
const dateLabel = ({start, end}) => !start ? "长期任务" : start === end ? start : start + " 至 " + end;
const due = (task) => home.dueFollowUps.includes(task.id);

function clockText(ms) {
  const totalSeconds = Math.ceil(Math.max(0, ms) / 1000);
  const seconds = String(totalSeconds % 60).padStart(2, "0");
  return String(Math.floor(totalSeconds / 60)).padStart(2, "0") + ":" + seconds;
}

function localInput(date) {
  const local = new Date(date.getTime() - date.getTimezoneOffset() * 60_000);
  return local.toISOString().slice(0, 16);
}

function button(action, label, id = 0, style = "subtle", agentId = 0) {
  return '<button type="button" class="button ' + style + '" data-action="' + action + '" data-id="' + id + '" data-agent-id="' + agentId + '">' + label + '</button>';
}

function tag(text, urgent = false) {
  return '<span class="tag' + (urgent ? ' hot' : '') + '">' + escape(text) + '</span>';
}

function recommendation(task) {
  const end = dates(task).end;
  if (task.priority === "p0" || task.priority === "p1") return "优先级 " + priorities[task.priority];
  if (end && end < home.today) return "已经逾期";
  if (end === home.today) return "今天截止";
  if (task.status === "paused") return "最近暂停，可接着做";
  return end ? "按截止日期推荐" : "长期任务";
}

function taskStatus(task, parent, date) {
  if (onHold(task) || task.status === "active" || task.status === "done") return states[task.status];
  if (onHold(parent)) return parent.status === "blocked" ? "主任务卡住" : "主任务等待中";
  const groupStatus = groupStates[task.childProgress?.status];
  if (groupStatus) return groupStatus;
  if (date.start > home.today) return "未到开始日期";
  if (task.status === "ready" && task.agents?.some((agent) => agent.status !== "accepted")) return "等待 AI 步骤";
  return states[task.status];
}

function taskCard(task, options = {}) {
  const parent = tasks.get(task.parentId);
  const date = dates(task);
  const progress = task.childProgress;
  const focusedChild = tasks.get(progress?.activeChildId);
  const agents = task.agents ?? [];
  const pending = agents.some((agent) => agent.status !== "accepted");
  const tags = [
    options.recommended && tag("推荐"),
    tag("优先级 · " + priorities[task.priority], task.priority === "p0"),
    date.end && date.end < home.today && task.status !== "done" && tag("逾期", true),
    statusTag(taskStatus(task, parent, date)),
    task.interruptedBy && statusTag("被打断"),
    home.readyToResume.includes(task.id) && statusTag("待继续"),
    due(task) && statusTag("跟进已到期"),
    progress && !options.grouped && tag(progress.completed + "/" + progress.total + " 子任务"),
    progress?.waiting > 0 && tag(progress.waiting + " 项等待"),
    progress?.blocked > 0 && tag(progress.blocked + " 项卡住"),
    ...(task.tags ?? []).map(({name, color}) => '<span class="tag task-tag"><i aria-hidden="true" style="background:' +
      escape(color) + '"></i>' + escape(name) + '</span>'),
  ].filter(Boolean).join("");
  const plan = parent && !options.child ? parent.title + " · " : "";
  const dateText = dateLabel(date);
  const details = [
    plan + dateText,
    task.description,
    focusedChild && "当前专注 · " + focusedChild.title,
    options.recommended && "推荐理由 · " + recommendation(task),
    task.resume && task.status !== "done" && "续做 · " + task.resume,
    onHold(task) && states[task.status] + " · " + task.reason + (task.followUp ? "\n跟进 · " + displayDate(task.followUp) : ""),
    task.interruptedBy && "切换到 · " + task.interruptedBy.title,
    task.outcome && "成果 · " + task.outcome,
  ].filter(Boolean).map((text) => "<p>" + escape(text) + "</p>").join("");
  let actions = "";
  if (onHold(task)) {
    actions = button("unblock", task.status === "blocked" ? "解除卡住" : "解除等待", task.id, "secondary") + button("snooze", due(task) ? "稍后提醒" : "更改提醒", task.id);
  } else if (task.status !== "done") {
    if (!home.clock.breakUntil && home.suggestions.includes(task.id)) {
      actions += button("start", task.status === "paused" || home.readyToResume.includes(task.id) ? "继续" : "开始", task.id, "secondary");
    }
    if (task.status === "active") actions += button("pause", "暂停", task.id, "secondary");
    if (!onHold(parent)) {
      if (active()?.parentId !== task.id) actions += button("wait", "标记等待", task.id) + button("block", "标记卡住", task.id);
      if ((!progress || progress.total === progress.completed) && !pending) actions += button("complete", "完成", task.id);
    }
    if (!parent) actions += button("child", "添加子任务", task.id);
  }
  actions += button("edit", "编辑", task.id);
  if (task.status !== "done" && home.agentEnabled) actions += button("agent_link", "关联 Agent", task.id);
  actions += button("delete", "删除", task.id, "danger-text");
  const link = task.link ? button("link", "打开成果链接 ↗", task.id) : "";
  const agentCards = agents.filter((agent) => !options.lane || agent.status === options.lane || (options.lane === "ready" && agent.status === "accepted"))
    .map((agent) => agentCard(task, agent)).join("");
  const target = options.grouped ? ' id="task-' + task.id + '"' : '';
  const heading = options.child ? "h4" : "h3";
  return '<article class="task' + (options.child ? ' child' : '') + '"' + target + '>' +
    '<div class="tags">' + tags + '</div><' + heading + '>' + escape(task.title) + '</' + heading + '>' + details + agentCards +
    (actions || link ? '<div class="actions task-actions">' + actions + link + '</div>' : '') +
    (options.subtasks ?? "") + '</article>';
}

function taskGroup(task, recommendedId, items = children(task)) {
  const progress = task.childProgress;
  const subtasks = items.length ? '<section class="subtasks" aria-label="子任务">' +
    '<div class="subtask-heading"><strong>子任务</strong><span>已完成 ' + progress.completed + ' / ' + progress.total + '</span></div>' +
    items.map((child) => taskCard(child, { grouped: true, child: true, recommended: child.id === recommendedId })).join("") +
    '</section>' : "";
  return '<section class="task-group" aria-label="' + escape(task.title) + '">' +
    taskCard(task, { grouped: true, recommended: task.id === recommendedId, subtasks }) + '</section>';
}

function allTasksView() {
  const filterSelect = (key, label, options) => '<label>' + label + '<select data-filter="' + key + '">' +
    [['', '全部'], ...options].map(([value, text]) => '<option value="' + escape(value) + '"' +
      (value === filters[key] ? ' selected' : '') + '>' + escape(text) + '</option>').join("") + '</select></label>';
  const statusOf = (task) => taskStatus(task, tasks.get(task.parentId), dates(task));
  const statusesOf = (task) => [statusOf(task), task.interruptedBy && "被打断",
    home.readyToResume.includes(task.id) && "待继续",
    ...(task.agents ?? []).filter((agent) => !home.settings.hideAIProgress || !["running", "review"].includes(agent.status))
      .map((agent) => agentStates[agent.status])].filter(Boolean);
  const statuses = [...new Set(home.tasks.flatMap(statusesOf))];
  const tagNames = new Map();
  for (const task of home.tasks) {
    for (const tag of task.tags ?? []) tagNames.set(tag.name.toLowerCase(), tag.name);
  }
  const tagOptions = [...tagNames].sort((a, b) => a[1].localeCompare(b[1], "zh-CN"));
  const keepSelection = (options, value) => value && !options.some(([key]) => key === value) ? [...options, [value, value]] : options;
  const matches = (task) => {
    const {start, end} = dates(task);
    const time = filters.time;
    if (time === "date" && !(start && start <= filters.date && filters.date <= end)) return false;
    if (time === "long" && start) return false;
    if (time === "scheduled" && !start) return false;
    if (time === "today" && !(start && start <= home.today && end >= home.today)) return false;
    if (time === "future" && start <= home.today) return false;
    if (time === "overdue" && !(end && end < home.today && task.status !== "done")) return false;
    return (!filters.status || statusesOf(task).includes(filters.status)) &&
      (!filters.tag || task.tags?.some((tag) => tag.name.toLowerCase() === filters.tag));
  };
  const groups = home.tasks.filter((task) => !task.parentId).map((task) => {
    const items = children(task).filter(matches);
    return matches(task) || items.length ? taskGroup(task, undefined, items) : "";
  }).join("");
  return '<section class="panel task-filters" aria-label="筛选任务">' +
    filterSelect("time", "时间", [["date", "指定日期"], ["long", "长期任务"], ["scheduled", "有日期"], ["today", "覆盖今天"], ["future", "未到开始日期"], ["overdue", "已逾期"]]) +
    (filters.time === "date" ? '<label>指定日期<input type="date" data-filter="date" value="' + escape(filters.date) + '"></label>' : "") +
    filterSelect("status", "状态", keepSelection(statuses.map((status) => [status, status]), filters.status)) +
    filterSelect("tag", "标签", keepSelection(tagOptions, filters.tag)) +
    '</section><div class="task-groups">' + (groups || '<div class="panel"><p class="empty">' +
      (home.tasks.length ? "没有符合筛选条件的任务。" : "添加第一项任务。") + '</p></div>') + '</div>';
}

function todayGroups() {
  const groups = new Set(home.suggestions.map((id) => tasks.get(id).parentId || id));
  const tracked = new Set([...home.queue.running, ...home.queue.waiting, ...home.queue.blocked, ...home.queue.review]);
  const todayStart = new Date(home.today + "T00:00:00").getTime();
  for (const task of home.tasks) {
    const relevant = task.status === "done" ? task.completedAt >= todayStart : dates(task).start <= home.today || tracked.has(task.id);
    if (relevant) groups.add(task.parentId || task.id);
  }
  return Array.from(groups, (id) => tasks.get(id));
}

function followUpSummary(task) {
  const title = [tasks.get(task.parentId)?.title, task.title].filter(Boolean).join(" › ");
  const reminder = task.followUp ? displayDate(task.followUp) : "未设置跟进时间";
  return '<a class="follow-up" href="#task-' + task.id + '"><strong>' + escape(title) + '</strong>' +
    '<span>' + statusTag(due(task) ? "跟进已到期" : states[task.status]) + ' ' + escape(reminder) + '</span></a>';
}

function agentCard(task, agent) {
  let actions = agent.url ? button("agent_open", "打开会话 ↗", task.id, "secondary", agent.id) : "";
  if (task.status !== "done") {
    if (agent.status === "review") actions += button("agent_accept", "验收步骤", task.id, "primary", agent.id);
    if (agent.status !== "accepted") actions += button("agent_update", "更新状态", task.id, "subtle", agent.id);
    actions += button("agent_unlink", "解除关联", task.id, "subtle", agent.id);
  }
  const hideStatus = home.settings.hideAIProgress && ["running", "review"].includes(agent.status);
  return '<section class="agent-step"><div class="tags">' + (hideStatus ? "" : statusTag(agentStates[agent.status])) +
    '<strong>' + escape(agent.name + " · " + agent.step) + '</strong></div>' +
    (agent.detail ? '<p>' + escape(agent.detail) + '</p>' : '') +
    '<div class="actions">' + actions + '</div></section>';
}

function queueView() {
  const showAIProgress = !home.settings.hideAIProgress;
  const suggestions = home.suggestions.filter((id) => !home.readyToResume.includes(id));
  const paused = new Set(home.tasks.filter((task) => task.status === "paused" &&
    dates(task).start <= home.today && !home.readyToResume.includes(task.id)).map((task) => task.id));
  const pausedIDs = [...suggestions.filter((id) => paused.delete(id)), ...paused];
  const readyIDs = suggestions.filter((id) => tasks.get(id).status === "ready");
  const completedIDs = home.tasks.filter((task) => task.status === "done")
    .sort((a, b) => b.completedAt - a.completedAt).map((task) => task.id);
  const lanes = [
    ["active", "专注中", home.activeId ? [home.activeId] : []],
    ...(showAIProgress ? [["running", "AI 执行中", home.queue.running.filter((id) =>
      tasks.get(id).agents?.some((agent) => agent.status === "running"))]] : []),
    ["waiting", "等待中", home.queue.waiting],
    ["blocked", "卡住", home.queue.blocked],
    ...(showAIProgress ? [["review", "待验收", home.queue.review]] : []),
    ["resume", "待继续", home.readyToResume],
    ["paused", "已暂停", pausedIDs],
    ["ready", "可做", readyIDs],
    ["future", "未到开始日期", home.tasks.filter((task) =>
      ["ready", "paused"].includes(task.status) && dates(task).start > home.today).map((task) => task.id)],
    ["done", "已完成", completedIDs],
  ];
  const legend = [
    ["任务状态", [...Object.values(states), "被打断", "待继续"]],
    ["主任务进度", Object.values(groupStates)],
    ["日期与依赖", ["跟进已到期", "未到开始日期", "主任务等待中", "主任务卡住"]],
    ["AI 步骤", [...(showAIProgress ? [agentStates.running, agentStates.review] : []),
      ...(home.agentEnabled ? ["等待 AI 步骤", agentStates.blocked, agentStates.accepted] : [])]],
  ];
  return '<section class="panel queue-status-guide" aria-label="状态说明"><h2>状态说明</h2><div class="status-groups">' +
    legend.filter(([, statuses]) => statuses.length).map(([title, statuses]) =>
      '<section><h3>' + title + '</h3><div class="tags">' + statuses.map((status) => statusTag(status)).join("") +
      '</div></section>').join("") + '</div></section><div class="queue">' + lanes.map(([lane, label, ids]) =>
    '<section class="panel queue-lane" data-lane="' + lane + '" aria-label="' + label + '">' +
    '<div class="panel-heading"><h2>' + statusTag(label) + '</h2><span class="count">' + ids.length + '</span></div>' +
    (ids.map((id) => taskCard(tasks.get(id), { lane })).join("") || '<p class="empty">暂无任务</p>') +
    '</section>'
  ).join("") + '</div>';
}

function focus() {
  const current = active();
  const clock = home.clock;
  const readyToReturn = clock.breakUntil && clock.breakUntil <= home.now;
  const breakDue = !clock.breakUntil && clock.focusMS >= clock.goalMS;
  const next = tasks.get(home.suggestions[0]);
  const previous = tasks.get(clock.returnId);
  const canContinue = home.suggestions.includes(clock.returnId) && !home.readyToResume.includes(clock.returnId);
  if (clock.breakUntil) return {
    label: readyToReturn ? "休息结束" : "正在休息",
    title: readyToReturn ? "准备好继续了吗？" : "休息一下",
    description: readyToReturn && canContinue ? [previous.title, previous.resume].filter(Boolean).join(" · ") : "",
    actions: readyToReturn ? button("return", canContinue ? "继续工作" : "结束休息", 0, "primary") : "",
  };
  if (current) return {
    label: breakDue ? "该休息了" : "正在专注",
    title: current.title,
    description: [tasks.get(current.parentId)?.title, current.resume && "续做 · " + current.resume].filter(Boolean).join(" · "),
    actions: breakDue
      ? button("break", "开始休息", 0, "primary") + button("later", "延后 10 分钟")
      : button("pause", "暂停", current.id, "primary") + button("wait", "标记等待", current.id) +
        button("block", "标记卡住", current.id) +
        (children(current).every((item) => item.status === "done") && !(current.agents ?? []).some((agent) => agent.status !== "accepted")
          ? button("complete", "完成", current.id) : "") + (home.agentEnabled ? button("agent_link", "关联 Agent", current.id) : "") +
        button("delete", "删除", current.id),
  };
  return {
    label: breakDue ? "该休息了" : "当前专注",
    title: next?.title ?? "还没有开始专注",
    description: next ? [tasks.get(next.parentId)?.title, "推荐 · " + recommendation(next)].filter(Boolean).join(" · ") :
      "添加一项任务，或从全部任务选择。",
    actions: breakDue ? button("break", "开始休息", 0, "primary") + button("later", "延后 10 分钟") :
      next ? button("start", next.status === "paused" || home.readyToResume.includes(next.id) ? "继续任务" : "开始专注", next.id, "primary") : "",
  };
}

function updateDial() {
  if (!$("dial")) return;
  const clock = home.clock;
  const left = clock.breakUntil ? clock.breakUntil - home.now : clock.goalMS - clock.focusMS;
  const breakLength = clock.breakMS || home.settings.break * 60_000;
  const progress = clock.breakUntil ? 1 - left / breakLength : clock.focusMS / clock.goalMS;
  $("dial").style.setProperty("--progress", Math.min(1, Math.max(0, progress)) * 360 + "deg");
  $("dial-value").textContent = clockText(left);
  $("dial-label").textContent = clock.breakUntil ? "休息剩余" : "距下次休息";
}

function render() {
  const date = new Date(home.today + "T12:00:00");
  $("today-date").textContent = new Intl.DateTimeFormat("zh-CN", { year: "numeric", month: "long", day: "numeric", weekday: "long" }).format(date);
  $("page-title").textContent = views[view];
  document.querySelectorAll("[data-view]").forEach((nav) => {
    nav.classList.toggle("selected", nav.dataset.view === view);
    if (nav.dataset.view === view) nav.setAttribute("aria-current", "page");
    else nav.removeAttribute("aria-current");
  });
  const followUps = waiting(home, tasks);
  const dueCount = home.dueFollowUps.length;
  $("nav-count").hidden = dueCount === 0;
  $("nav-count").textContent = dueCount;
  $("queue-count").hidden = home.settings.hideAIProgress || home.queue.review.length === 0;
  $("queue-count").textContent = home.queue.review.length;
  const layout = JSON.stringify([view, filters, home.today, home.tasks, home.suggestions, home.readyToResume, home.activeId,
    home.clock.breakUntil, home.clock.focusMS >= home.clock.goalMS,
    home.clock.breakUntil > 0 && home.clock.breakUntil <= home.now, home.dueFollowUps, home.settings.hideAIProgress]);
  if (layout === lastLayout) {
    updateDial();
    return;
  }
  lastLayout = layout;
  const focused = document.activeElement;
  const actionFocus = $("content").contains(focused) && focused.dataset.action ?
    { action: focused.dataset.action, id: focused.dataset.id, agentId: focused.dataset.agentId,
      lane: focused.closest("[data-lane]")?.dataset.lane } : null;
  const quickFocus = focused === $("quick-title");
  const cursor = quickFocus ? focused.selectionStart : null;
  if (view === "today") {
    $("content").replaceChildren($("today-layout").content.cloneNode(true));
    const card = focus();
    $("focus-label").textContent = card.label;
    $("focus-title").textContent = card.title;
    $("focus-description").textContent = card.description;
    $("focus-actions").innerHTML = card.actions;
    const groups = todayGroups();
    $("today-count").textContent = groups.length;
    $("waiting-count").textContent = followUps.length;
    $("today-list").innerHTML = groups.map((task) => taskGroup(task, home.suggestions[0])).join("") ||
      '<p class="empty">今天没有任务。</p>';
    $("waiting-list").innerHTML = followUps.map(followUpSummary).join("") ||
      '<p class="empty">目前没有等待中的任务。</p>';
    $("quick-title").value = quickDraft;
    if (quickFocus) {
      $("quick-title").focus();
      $("quick-title").setSelectionRange(cursor, cursor);
    }
    updateDial();
  } else if (view === "waiting") {
    const waitingHTML = followUps.map((task) => taskCard(task)).join("") ||
      '<p class="empty">目前没有等待中的任务。</p>';
    $("content").innerHTML = '<section class="panel" aria-label="待跟进任务">' + waitingHTML + '</section>';
  } else if (view === "queue") {
    $("content").innerHTML = queueView();
  } else {
    $("content").innerHTML = allTasksView();
    if (focused.dataset.filter) $("content").querySelector('[data-filter="' + focused.dataset.filter + '"]')?.focus();
  }
  if (actionFocus) {
    Array.from($("content").querySelectorAll("[data-action]"))
      .find((item) => item.dataset.action === actionFocus.action && item.dataset.id === actionFocus.id &&
        item.dataset.agentId === actionFocus.agentId && item.closest("[data-lane]")?.dataset.lane === actionFocus.lane)?.focus();
  }
}

async function refresh() {
  if (fetching) return;
  fetching = true;
  try {
    home = await bridge("Home");
    tasks = new Map(home.tasks.map((task) => [task.id, task]));
    render();
  } catch (error) {
    showError($("error"), "读取任务失败。 " + (error.message ?? error));
  } finally {
    fetching = false;
  }
}

function showError(element, message) {
  element.hidden = !message;
  element.textContent = message;
}

async function execute(command) {
  await bridge("Execute", command);
  showError($("error"), "");
  await refresh();
}

function textField(name, label, value = "", options = "") {
  return '<label>' + label + '<input name="' + name + '" value="' + escape(value) + '" ' + options + '></label>';
}

function textArea(name, label, value = "", options = "") {
  return '<label>' + label + '<textarea name="' + name + '" ' + options + '>' + escape(value) + '</textarea></label>';
}

function noteField(task) {
  return textArea("note", "回来后从哪一步继续？", task.resume, 'maxlength="500" placeholder="例如：已核完前三页，从第四页开始"');
}

function dialog(title, fields, label, submit, danger = false) {
  $("dialog-title").textContent = title;
  $("form-fields").innerHTML = fields;
  $("submit-dialog").textContent = label;
  $("submit-dialog").className = "button " + (danger ? "danger" : "primary");
  showError($("form-error"), "");
  submitDialog = submit;
  $("dialog").showModal();
  ($("form-fields").querySelector("input, textarea, select") ?? $("cancel-dialog")).focus();
}

function planDialog(action, existing, parent) {
  const title = existing ? "编辑任务" : parent ? "添加子任务" : "新建任务";
  const name = textField("title", "任务标题", existing?.title, 'required maxlength="160"');
  const days = parent
    ? '<p class="note">' + escape(parent.title + " · " + dateLabel(parent)) + '</p>' +
      textField("start", "指定日期（留空则沿用大任务安排）", existing?.start,
        parent.start ? 'type="date" min="' + parent.start + '" max="' + parent.end + '"' : 'type="date"')
    : '<div class="form-row">' + textField("start", "开始日期（选填）", existing?.start, 'type="date"') +
      textField("end", "截止日期（选填）", existing?.end, 'type="date"') + '</div>' +
      '<p class="note">日期全空为长期任务。只选一个日期时，按当天安排。</p>';
  const selected = existing?.priority ?? "p3";
  const priority = '<label>优先级<select name="priority">' + Object.entries(priorities)
    .map(([key, label]) => '<option value="' + key + '"' + (key === selected ? " selected" : "") + '>' + label + '</option>')
    .join("") + '</select></label>';
  const description = textArea("description", "任务说明（选填）", existing?.description, 'maxlength="2000"');
  const completed = existing?.status === "done";
  const outcome = completed ? textArea("outcome", "成果说明（选填）", existing.outcome, 'maxlength="2000"') +
    textField("link", "成果链接（选填）", existing.link, 'type="url" maxlength="2048" placeholder="https://"') : "";
  const knownTags = new Map(home.tasks.flatMap((task) => task.tags ?? []).map((tag) => [tag.name.toLowerCase(), tag]));
  const tagFields = '<fieldset class="tag-editor"><legend>标签</legend><datalist id="tag-names">' +
    [...knownTags.values()].map((tag) => '<option value="' + escape(tag.name) + '"></option>').join("") +
    '</datalist><div id="tag-rows">' + (existing?.tags ?? []).map(tagRow).join("") +
    '</div><button type="button" class="button secondary" id="add-tag">添加标签</button></fieldset>';
  dialog(title, name + days + priority + description + tagFields + outcome, "保存", (form) => ({
    action, id: existing?.id, parentId: parent?.id, title: form.get("title"),
    start: form.get("start"), end: form.get("end") ?? "", priority: form.get("priority"), description: form.get("description"),
    tags: form.getAll("tagName").map((name, index) => ({ name, color: form.getAll("tagColor")[index] })),
    ...(completed ? { outcome: form.get("outcome"), link: form.get("link") } : {}),
  }));
  const rows = $("tag-rows");
  const add = $("add-tag");
  add.disabled = rows.children.length >= 20;
  add.onclick = () => {
    rows.insertAdjacentHTML("beforeend", tagRow());
    add.disabled = rows.children.length >= 20;
    rows.lastElementChild.querySelector("input").focus();
  };
  rows.onclick = (event) => {
    const remove = event.target.closest("[data-remove-tag]");
    if (!remove) return;
    const row = remove.closest(".tag-row");
    const next = row.nextElementSibling ?? row.previousElementSibling;
    row.remove();
    add.disabled = false;
    (next?.querySelector("input") ?? add).focus();
  };
  rows.onchange = (event) => {
    if (event.target.name !== "tagName") return;
    const known = knownTags.get(event.target.value.trim().toLowerCase());
    const color = event.target.closest(".tag-row").querySelector('[name="tagColor"]');
    if (known && !color.dataset.custom) color.value = known.color;
  };
  rows.oninput = (event) => {
    if (event.target.name === "tagColor") event.target.dataset.custom = "true";
  };
}

function tagRow({name = "", color = "#54734d"} = {}) {
  return '<div class="tag-row"><input name="tagName" aria-label="标签名称" placeholder="标签名称" list="tag-names" maxlength="30" required value="' +
    escape(name) + '"><input type="color" name="tagColor" aria-label="标签颜色" value="' + escape(color) + '"' +
    (name ? ' data-custom="true"' : '') + '><button type="button" class="button subtle" data-remove-tag>移除</button></div>';
}

function handleAction(action, id, agentId) {
  const task = tasks.get(id);
  const agent = task?.agents?.find((item) => item.id === agentId);
  const current = active();
  const activeId = home.activeId;
  switch (action) {
    case "create": return planDialog("create");
    case "widget": return bridge("ShowWidget");
    case "child": return planDialog("create", null, task);
    case "edit": return planDialog("edit", task, tasks.get(task.parentId));
    case "delete": {
      const count = children(task).length;
      return dialog("删除「" + task.title + "」",
        '<p class="note">' + (count ? "将删除此任务和 " + count + " 个子任务。" : "将删除此任务。") + '</p>',
        "确认删除", () => ({ action, id, includeChildren: count > 0 }), true);
    }
    case "agent_link":
      return dialog("关联 Agent · " + task.title,
        '<label>来源<select name="provider"><option value="codex">Codex</option><option value="claude">Claude Code</option><option value="workbuddy">WorkBuddy</option><option value="custom">其他 Agent</option></select></label>' +
        textField("name", "Agent 名称", "", 'required maxlength="80" placeholder="例如：前端 Agent"') +
        textField("step", "负责步骤", "", 'required maxlength="200"') +
        textField("sessionId", "会话 ID（自动接收状态时填写）", "", 'maxlength="128"') +
        textField("url", "会话网址（选填，Codex 和 WorkBuddy 可用 ID 跳转）", "", 'type="url" maxlength="2048"'), "关联", (form) => ({
          action, id, agent: Object.fromEntries(form),
        }));
    case "agent_open":
      return bridge("OpenAgent", id, agentId);
    case "agent_update": {
      const options = ["running", "blocked", "review"].map((status) =>
        '<option value="' + status + '"' + (agent.status === status ? " selected" : "") + '>' + agentStates[status] + '</option>').join("");
      return dialog("更新 · " + agent.step, '<label>状态<select name="status">' + options + '</select></label>' +
        textArea("detail", "进展或卡住的原因", agent.detail, 'maxlength="1000"'), "保存", (form) => ({
          action, id, agent: { id: agentId, status: form.get("status"), detail: form.get("detail") },
        }));
    }
    case "agent_unlink":
      return dialog("解除 Agent 关联", '<p class="note">' + escape(agent.name + " · " + agent.step) + '</p>', "解除关联",
        () => ({ action, id, agent: { id: agentId } }));
    case "agent_accept":
      return execute({ action, id, agent: { id: agentId } });
    case "start": {
      const context = task.resume ? '<p class="note">续做 · ' + escape(task.resume) + '</p>' : "";
      if (!current && !context) return execute({ action, id, activeId });
      const fields = context + (current ? '<p class="muted">暂停「' + escape(current.title) + '」</p>' + noteField(current) : "");
      return dialog((current ? "切换到 · " : "继续 · ") + task.title, fields, current ? "确认切换" : "继续", (form) => ({
        action, id, activeId, note: form.get("note"),
      }));
    }
    case "pause":
      return dialog("暂停 · " + task.title, noteField(task), "保存并暂停", (form) => ({ action, id, note: form.get("note") }));
    case "break":
      if (!current) return execute({ action, activeId });
      return dialog("开始休息", noteField(current), "开始休息", (form) => ({ action, activeId, note: form.get("note") }));
    case "wait":
    case "block":
    case "snooze": {
      const isSnooze = action === "snooze";
      const when = isSnooze || action === "wait" ? localInput(new Date(Math.max(home.now + 30 * 60_000, task.followUp))) : "";
      const fields = (isSnooze ? "" : textArea("reason", action === "block" ? "卡住原因" : "等待原因", "", 'required maxlength="500"') + noteField(task)) +
        textField("followUp", isSnooze ? "跟进时间" : "跟进时间（选填）", when, isSnooze ? 'type="datetime-local" required' : 'type="datetime-local"');
      const label = isSnooze ? "更改提醒" : action === "block" ? "标记卡住" : "标记等待";
      return dialog(label + " · " + task.title, fields, "保存", (form) => ({
        action, id, note: form.get("note"), reason: form.get("reason") ?? "",
        followUp: form.get("followUp") ? new Date(form.get("followUp")).getTime() : 0,
      }));
    }
    case "complete":
      return dialog("完成 · " + task.title,
        textArea("outcome", "成果说明（选填）", "", 'maxlength="2000"') +
        textField("link", "成果链接（选填）", "", 'type="url" maxlength="2048" placeholder="https://"'), "确认完成", (form) => ({
          action, id, outcome: form.get("outcome"), link: form.get("link"),
        }));
    case "settings":
      return dialog("设置", '<div class="form-row">' +
        textField("focus", "专注（分钟）", home.settings.focus, 'type="number" min="1" max="240" required') +
        textField("break", "休息（分钟）", home.settings.break, 'type="number" min="1" max="120" required') + '</div>' +
        '<label class="checkbox"><input type="checkbox" name="showAIProgress"' +
        (home.settings.hideAIProgress ? "" : " checked") + '>显示 AI 执行中和待验收</label>', "保存", (form) => ({
          action, settings: { focus: Number(form.get("focus")), break: Number(form.get("break")) },
          hideAIProgress: !form.has("showAIProgress"),
        }));
    case "link": return Browser.OpenURL(task.link);
    default: return execute({ action, id });
  }
}

async function perform(action, errorSurface) {
  if (busy) return;
  busy = true;
  try {
    await action();
  } catch (error) {
    showError(errorSurface, error.message ?? String(error));
  } finally {
    busy = false;
  }
}

document.addEventListener("click", (event) => {
  const nav = event.target.closest("[data-view]");
  if (nav && home) {
    view = nav.dataset.view;
    render();
  }
  const control = event.target.closest("[data-action]");
  if (control && home) {
    void perform(() => handleAction(control.dataset.action, Number(control.dataset.id), Number(control.dataset.agentId)), $("error"));
  }
});
$("content").addEventListener("input", (event) => {
  if (event.target.id === "quick-title") quickDraft = event.target.value;
});
$("content").addEventListener("change", (event) => {
  const key = event.target.dataset.filter;
  if (!key) return;
  filters[key] = key === "date" ? event.target.value || home.today : event.target.value;
  if (key === "time") filters.date = filters.time === "date" ? home.today : "";
  render();
});
$("content").addEventListener("submit", (event) => {
  if (event.target.id !== "quick-add") return;
  event.preventDefault();
  const title = new FormData(event.target).get("title");
  void perform(async () => {
    await execute({ action: "create", title });
    quickDraft = "";
    if ($("quick-title")) $("quick-title").value = "";
  }, $("error"));
});
$("dialog-form").addEventListener("submit", (event) => {
  event.preventDefault();
  void perform(async () => {
    await execute(submitDialog(new FormData(event.target)));
    $("dialog").close();
  }, $("form-error"));
});
$("close-dialog").onclick = $("cancel-dialog").onclick = () => $("dialog").close();
for (const target of ["waiting", "queue"]) {
  Events.On("navigate:" + target, () => {
    view = target;
    if (home) render();
    void refresh();
  });
}
document.addEventListener("visibilitychange", () => {
  if (!document.hidden) void refresh();
});
void refresh();
setInterval(() => {
  if (!document.hidden && !busy) void refresh();
}, 1000);
