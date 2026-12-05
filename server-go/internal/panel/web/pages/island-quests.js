// 岛屿任务页：原「岛屿」页的行内任务面板独立成页。
//
// 拆页背景：原 `pages/islands.js` 里点岛屿行会在表格下方就地展开一个半屏任务面板
// （阶段条、营地尸群任务、侧任务、限时任务、运行时增删）。这段现在整块搬到本页。
//
// 与旧实现的差别只有两处，都不涉及读写逻辑：
//   1. 岛由页顶「查看岛」下拉选定，不再靠表格行展开。深链 #quest/<configId> 由
//      **路由层**解析后经 DI7D.params().quest 传进来（旧实现是页面自己读 location.hash，
//      现在解析已上移到 core.js，两处同时解析会打架）。
//   2. 不再改动其它页面的 DOM。旧实现通过 syncSurvivorCell 去改岛屿页表格里那一格，
//      拆页后那格不在本页，改为刷新本页自己的进度显示。
//
// 数据口径完全没变：
//   读 `GET /api/islands`（取岛列表与当前岛）、`GET /api/islands/<id>/quests`
//   写 `PUT /api/islands/<id>/quests`（阶段切换、尸群增删、侧任务与事件刷新）
//   **切岛接口不归本页**：当前岛的切换只在 island-progress 一处，
//   本页连它的 URL 都不该出现（QA 按字面 grep 该接口路径，所以这里不复述路径）。
'use strict';

(() => {
  // 任务动作直接改存档，点击前必须让人知道副作用，不能静默执行。
  const QUEST_ASK = {
    stage: '把幸存者数写成本阶段门槛？客户端下次轮询会换阶段，任务池随之更新。',
    'horde-arrive': '把抵达时间拨到现在？尸群会立即进入 48 小时袭击窗口，到期未清会扣幸存者与钢铁。',
    'horde-remove': '从存档删除这只尸群？删除后服务端会按数量上限重新补一只。',
    'side-respawn': '清空全部侧任务冷却？服务端下一轮会在空闲地点补刷。注意：世界推进只跑「当前岛」，非当前岛要切过去才会生效。',
    'event-trigger': '把事件锚点提前？服务端下一轮会立刻刷出限时任务。注意：世界推进只跑「当前岛」，非当前岛要切过去才会生效。',
  };

  const QUEST_TITLE = {
    stage: '设为当前阶段',
    'horde-arrive': '立即抵达',
    'horde-remove': '移除尸群',
    'side-respawn': '清空侧任务冷却',
    'event-trigger': '立即刷出限时任务',
  };

  const SKELETON = `
    <div class="card">
      <div class="card-head">
        <h2>岛屿任务</h2>
        <span class="card-sub">阶段任务链、运行时尸群与侧任务，面板每 4 秒自动刷新</span>
        <span class="spacer"></span>
        <div class="status-line" data-ref="quest-state">加载中…</div>
      </div>
      <div class="island-toolbar">
        <span class="muted">查看岛</span>
        <select data-ref="island-select"></select>
        <span class="hint">只切换查看，不改游戏里的当前岛（切换当前岛在「岛屿进度」页）。</span>
      </div>
      <div data-ref="quest-host"><div class="empty compact">选择一座岛查看任务链。</div></div>
    </div>
  `;

  const state = {
    list: [],
    current: '',
    viewId: '',
    quest: { data: null, stage: 0, timer: 0 },
  };

  const ui = {};

  // 从路由参数里取出要看的岛：第一次进页面时由 #quest/<configId> 传入。
  function paramQuestId() {
    const p = DI7D.params ? DI7D.params() : {};
    return p && p.quest ? String(p.quest) : '';
  }

  async function loadIslands() {
    const data = await DI7D.api('GET', '/api/islands');
    state.list = data.islands || [];
    state.current = data.current || '';
    if (!state.viewId) state.viewId = paramQuestId() || state.current;
    const sel = ui.islandSelect;
    // 未解锁岛也列出（允许查看它们的任务链做排查），但明确标注。
    sel.innerHTML = state.list
      .map((is) => `<option value="${DI7D.esc(is.configId)}">${DI7D.esc(is.name)}（序号 ${is.index}）${is.unlocked ? '' : ' · 未解锁'}</option>`)
      .join('');
    // 参数里的岛可能已不存在（存档换过），回落到当前岛。
    const exists = state.list.some((is) => is.configId === state.viewId);
    if (!exists) state.viewId = state.current || (state.list[0] || {}).configId || '';
    sel.value = state.viewId;
    const cur = state.list.find((is) => is.configId === state.viewId);
    ui.questState.textContent = cur
      ? `${cur.name}（序号 ${cur.index}）${cur.configId === state.current ? ' · 游戏内当前岛' : ''}`
      : '共 ' + state.list.length + ' 座岛';
  }

  async function openIsland(configId) {
    resetQuest();
    if (!configId) return;
    state.viewId = configId;
    // 深链写回地址栏：刷新后还能回到同一座岛的任务面板。
    history.replaceState(null, '', '#quest/' + encodeURIComponent(configId));
    await loadQuestDetail(true);
    // 加载期间可能已经换岛，别给旧面板挂轮询。
    if (state.viewId === configId) {
      state.quest.timer = setInterval(() => loadQuestDetail(false), 4000);
    }
  }

  function resetQuest() {
    if (state.quest.timer) {
      clearInterval(state.quest.timer);
      state.quest.timer = 0;
    }
    state.quest.data = null;
  }

  async function loadQuestDetail(resetStage) {
    const configId = state.viewId;
    if (!configId) return;
    try {
      const data = await DI7D.api('GET', '/api/islands/' + encodeURIComponent(configId) + '/quests');
      // 请求回来时可能已经换成别的岛，旧响应不能盖到新面板上。
      if (state.viewId !== configId) return;
      state.quest.data = data;
      if (resetStage) state.quest.stage = Number(data.progress.stageIndex || 0);
      renderQuestDetail();
    } catch (e) {
      if (state.viewId !== configId) return;
      // 错误态就地重试，不必让用户换到别的岛再换回来。
      DI7D.components.showState(ui.questHost, 'error', '任务链读取失败：' + e.message, {
        retry: () => { loadQuestDetail(false); },
      });
    }
  }

  function renderQuestDetail() {
    const data = state.quest.data;
    if (!data) return;
    const host = ui.questHost;
    const stages = data.stages || [];
    const progress = data.progress || {};
    const island = data.island || {};
    const stageIndex = Number(progress.stageIndex || 0);
    const viewIndex = Number(state.quest.stage || 0);
    const goal = Number(island.goal || 1);
    const survivors = Number(progress.survivors || 0);
    const pct = Math.max(0, Math.min(100, (survivors / goal) * 100));
    const parts = [];

    // 轮询每 4 秒整块重绘：先记滚动位置，重绘后放回去，否则面板会跳回顶部。
    const pages = document.getElementById('pages');
    const keepScroll = pages ? pages.scrollTop : 0;

    parts.push(`<div class="quest-head">
      <h2>${DI7D.esc(island.name || '岛屿')} · 任务面板</h2>
      <span class="count">自动刷新 4 秒</span>
      <span class="spacer"></span>
      <button class="btn mini" type="button" data-qgoto="island-progress">去改这座岛的进度</button>
    </div>`);

    // 统计压成一行：四项数字用四张卡片只会撑高面板，信息量并没有变多。
    parts.push(`<div class="qstats">
      <span class="qstat-inline"><span>幸存者</span><b>${survivors} / ${goal}</b></span>
      <span class="qstat-inline"><span>最高</span><b>${Number(progress.survivorsPeak || 0)}</b></span>
      <span class="qstat-inline"><span>阶段</span><b>${stageIndex + 1} / ${stages.length}</b></span>
      <span class="qstat-inline"><span>营地等级</span><b>${Number(progress.campLevel || 0)}</b></span>
      <span class="qstat-inline"><span>钢铁</span><b>${Number(progress.metal || 0)}</b></span>
    </div>`);
    // 进度比例是运行时数据，写进自定义属性；条的外形仍由 pages.css 定义。
    parts.push(`<div class="qbar"><i style="--bar-pct:${pct.toFixed(1)}%"></i></div>`);

    // 阶段条单行：门槛数字挪到下一行说明，按钮不再两行文字撑高。
    parts.push('<div class="seg stage-seg">' + stages.map((stage, index) => `
      <button class="seg-btn${index === viewIndex ? ' active' : ''}${stage.reached ? ' reached' : ''}" type="button" data-stage="${index}">
        阶段 ${index + 1}${index === stageIndex ? ' · 当前' : ''}
      </button>`).join('') + '</div>');

    const stage = stages[viewIndex];
    if (stage) {
      const camps = stage.camps || [];
      const sides = stage.sides || [];
      const events = stage.events || [];
      parts.push(`<div class="stage-detail">
        <span>门槛 ${stage.survivorsNeeded} 人</span>
        <span>僵尸等级 ${stage.zombieLevel}</span>
        <span>陷阱上限 ${stage.trapLimit}</span>
        <span>营地 ${camps.length} · 侧任务 ${sides.length} · 限时 ${events.length}</span>
      </div>`);
      if (viewIndex > stageIndex) {
        // 阶段判定只看最高幸存者数，所以「设为当前阶段」是把高水位抬到门槛，
        // 不改当前存活人数；也只能往更高阶段设，不能退回。
        parts.push(`<div class="qsec-head">
          <span class="count">正在查看更高阶段（服务端当前为阶段 ${stageIndex + 1}）</span>
          <span class="spacer"></span>
          <button class="btn mini primary" type="button" data-qaction="stage" data-stage="${viewIndex}">设为当前阶段（最高幸存者 ${stage.survivorsNeeded}）</button>
        </div>`);
      } else if (viewIndex < stageIndex) {
        parts.push(`<div class="qsec-head">
          <span class="count">正在查看已通过的阶段（服务端当前为阶段 ${stageIndex + 1}）；阶段按最高幸存者判定，不会退回。</span>
        </div>`);
      }
      // 空分节不再各占一行：阶段说明里已有数量汇总，全空时只提示一次。
      // 营地任务链的编号会跳过 .2：原版每阶段只挂 Easy/Hard/Boss 三档，Normal 档任务未被引用。
      parts.push(questSection('营地尸群任务', `${camps.length} 条 · 按权重抽签`, camps,
        '原版每阶段只挂 Easy/Hard/Boss 三档（.1/.3/.4）；Normal 档任务配置存在但未被任何阶段引用，所以编号会跳过 .2。'));
      parts.push(questSection('侧任务', `${sides.length} 条 · 同地点唯一`, sides));
      parts.push(questSection('限时任务', `${events.length} 条`, events));
      if (!camps.length && !sides.length && !events.length) {
        parts.push('<div class="empty compact">该阶段没有任务链数据</div>');
      }
      parts.push(rewardProgressSection(stage.rewards));
    }

    const runtime = data.runtime || {};
    const hordes = runtime.hordes || [];
    const sideRuntime = runtime.sides || [];
    const cooldowns = runtime.cooldowns || [];
    const eventRows = runtime.events || [];
    const runningTotal = hordes.length + sideRuntime.length + cooldowns.length + eventRows.length;
    // 分段指标行与卡片内的 .section-title 同源：左侧色条 + 计数 + 右侧动作。
    parts.push(`<div class="section-title qsec-head">运行时
      <span class="count">在途 ${hordes.length} · 侧任务 ${sideRuntime.length} · 冷却 ${cooldowns.length} · 限时 ${eventRows.length}</span>
      <span class="spacer"></span>
      ${cooldowns.length ? '<button class="btn mini" type="button" data-qaction="side-respawn">清空侧任务冷却</button>' : ''}
      <button class="btn mini" type="button" data-qaction="event-trigger">立即刷出限时任务</button>
    </div>`);
    // 手动增删走与游戏正式刷新同一条生成逻辑，只用于调试；不写冷却、不伪造任务。
    parts.push(`<div class="runtime-add">
      <span class="muted">手动添加</span>
      <select class="rt-select" data-add="horde" title="营地尸群类型">
        <option value="loot">简单档 · 战利品尸群</option>
        <option value="survivor">困难档 · 幸存者尸群</option>
      </select>
      <button class="btn mini" type="button" data-qaction="horde-add" data-add-source="horde">加尸群</button>
      <select class="rt-select" data-add="side" title="侧任务类型">
        <option value="4">收集补给</option>
        <option value="1">重启设施</option>
        <option value="3">营救幸存者</option>
      </select>
      <button class="btn mini" type="button" data-qaction="side-add" data-add-source="side">加侧任务</button>
    </div>`);
    parts.push(`<div class="qsec">
      ${runningTotal
        ? [
          runtimeRows(hordes, hordeActions),
          runtimeRows(sideRuntime, sideActions),
          runtimeRows(cooldowns),
          runtimeRows(eventRows, eventActions),
        ].filter(Boolean).join('')
        : '<div class="empty compact">当前没有在途尸群、存活的侧任务、冷却或限时尸群。</div>'}
    </div>`);

    host.innerHTML = '<div class="quest-panel">' + parts.join('') + '</div>';
    if (pages) pages.scrollTop = keepScroll;
  }

  function hordeActions(row) {
    const remove = miniAction('移除', 'horde-remove', `data-id="${DI7D.esc(row.id)}"`);
    if (row.state !== '在途') return remove;
    return miniAction('立即抵达', 'horde-arrive', `data-id="${DI7D.esc(row.id)}"`) + remove;
  }

  // 侧任务与限时尸群的手动删除：直接删存档实例，不进冷却。
  function sideActions(row) {
    return miniAction('删除', 'side-remove', `data-slot="${Number(row.slot || 0)}"`);
  }

  function eventActions() {
    return miniAction('删除', 'event-remove');
  }

  function questSection(title, count, items, hint) {
    if (!items.length) return '';
    return `<div class="qsec"><div class="section-title qsec-head">${title} <span class="count">${count}</span></div>
      ${hint ? `<p class="hint">${hint}</p>` : ''}
      <div class="task-list">${items.map((task) => `
      <div class="task">
        <span class="task-title"${task.subtitle ? ` title="${DI7D.esc(task.subtitle)}"` : ''}>${DI7D.esc(task.title)}</span>
        <span class="task-tags">${questTags(task)}</span>
      </div>`).join('')}</div></div>`;
  }

  function questTags(task) {
    const tags = [];
    if (task.tierName) {
      tags.push(`<span class="task-tag t${Math.min(Number(task.tier) || 0, 3)}">${DI7D.esc(task.tierName)}</span>`);
    }
    // 「尸群等级」与档位标签表达同一件事（hordeLevel 只是模型档，档位才是难度），
    // 两个都显示会让任务卡出现重复标签，界面只留档位。
    // 侧任务的标题已经由「地点 · 模式」拼成，再挂同字标签只是重复。
    if (task.modeName && !String(task.title || '').includes(task.modeName)) {
      tags.push(`<span class="task-tag">${DI7D.esc(task.modeName)}</span>`);
    }
    if (task.boss) tags.push('<span class="task-tag t3">首领</span>');
    if (task.boxReward) tags.push('<span class="task-tag warn">额外箱子</span>');
    return tags.join('');
  }

  function miniAction(label, action, extra) {
    const attrs = [`data-qaction="${action}"`];
    if (extra) attrs.push(extra);
    return `<button class="btn mini" type="button" ${attrs.join(' ')}>${label}</button>`;
  }

  function runtimeRows(rows, actions) {
    if (!rows.length) return '';
    return rows.map((row) => {
      const at = Number(row.at || 0);
      // 时间列只保留「绝对时间 · 剩余」两段；剩余为 0 时写「已到期」。
      const countdown = at ? fmtCountdown(at) : '';
      const time = at ? fmtAt(at) + (countdown ? ' · ' + countdown : '') : '-';
      return `
      <div class="rt-row">
        <span class="rt-title">${DI7D.esc(row.title || '-')}</span>
        <span class="rt-detail">${DI7D.esc(row.detail || '')}</span>
        <span class="rt-time">${time}</span>
        <span class="rt-state">${DI7D.esc(row.state || '')}</span>
        ${actions ? `<span class="rt-actions">${actions(row)}</span>` : ''}
      </div>`;
    }).join('');
  }

  function rewardProgressSection(rewards) {
    const head = '<div class="qsec"><div class="section-title qsec-head">阶段进度奖励 <span class="count">一次性领取</span></div>';
    const list = rewards || [];
    if (!list.length) return head + '<div class="empty compact">该阶段没有进度奖励</div></div>';
    // 配置名只放 title；数量与卡数分开写，0 数量不再显示成「数量 0 · 卡 2」。
    return head + list.map((row) => {
      const amount = Number(row.amount || 0);
      const cards = Number(row.cards || 0);
      const detail = [amount ? `数量 ${amount}` : '', cards ? `卡 ×${cards}` : ''].filter(Boolean).join(' · ') || '—';
      return `
      <div class="rt-row">
        <span class="rt-title"${row.config ? ` title="${DI7D.esc(row.config)}"` : ''}>${DI7D.esc(row.name)}</span>
        <span class="rt-time">${detail}</span>
        <span class="rt-state"></span>
      </div>`;
    }).join('') + '</div>';
  }

  function onQuestPanelClick(ev) {
    // 跳到进度页改这座岛的数字：原来这两块在同一页，现在分开了，给个直达入口。
    const goBtn = ev.target.closest('[data-qgoto]');
    if (goBtn) {
      DI7D.go(goBtn.dataset.qgoto);
      return;
    }
    const action = ev.target.closest('[data-qaction]');
    if (action) {
      runQuestCommand(action);
      return;
    }
    const tab = ev.target.closest('.seg-btn[data-stage]');
    if (tab) {
      state.quest.stage = Number(tab.dataset.stage);
      renderQuestDetail();
    }
  }

  async function runQuestCommand(btn) {
    const action = btn.dataset.qaction;
    const body = { action };
    if (btn.dataset.stage !== undefined) body.stage = Number(btn.dataset.stage);
    if (btn.dataset.id) body.id = btn.dataset.id;
    if (btn.dataset.slot !== undefined) body.slot = Number(btn.dataset.slot);
    // 添加类动作的类型/模式来自旁边的下拉：按钮只负责触发。
    if (btn.dataset.addSource) {
      const panel = btn.closest('.quest-panel');
      const sel = panel && panel.querySelector(`select[data-add="${btn.dataset.addSource}"]`);
      const value = sel ? sel.value : '';
      if (btn.dataset.addSource === 'horde') body.kind = value || 'loot';
      else body.mode = Number(value || 4);
    }
    const ask = QUEST_ASK[action];
    if (ask) {
      const ok = await DI7D.confirm({
        title: QUEST_TITLE[action] || '执行操作',
        body: ask,
        confirmText: '执行',
        danger: action === 'horde-remove',
      });
      if (!ok) return;
    }
    btn.disabled = true;
    try {
      const data = await DI7D.api(
        'PUT',
        '/api/islands/' + encodeURIComponent(state.viewId) + '/quests',
        body,
      );
      state.quest.data = data;
      renderQuestDetail();
      DI7D.toast('已写入，服务端下次轮询生效', 'ok');
    } catch (e) {
      DI7D.toast(e.message, 'err');
    } finally {
      btn.disabled = false;
    }
  }

  /* ---------- 工具 ---------- */

  // 任务面板的时间跨度是几小时到几天，只给时分对不上日期，这里带上月日。
  function fmtAt(ms) {
    if (!ms) return '-';
    const d = new Date(ms);
    const p = (n) => String(n).padStart(2, '0');
    return `${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
  }

  function fmtCountdown(at) {
    if (!at) return '';
    // 注意入参是绝对时间戳：before 曾把时间戳直接当剩余毫秒传给 fmt.left，
    // 面板因此显示「20771 天 17 小时」这种荒唐值。
    const left = at - Date.now();
    if (left <= 0) return '已到期';
    return '剩 ' + DI7D.fmt.left(left);
  }

  DI7D.page({
    id: 'island-quests',
    title: '岛屿任务',
    type: 'saves',
    group: '岛屿',
    icon: '☰',
    desc: '按岛查看阶段任务链、在途尸群与侧任务，可手动调整运行时状态',
    order: 20,
    hidden: true,

    mount({ body, actions }) {
      body.append(DI7D.h(SKELETON));
      ui.islandSelect = body.querySelector('[data-ref="island-select"]');
      ui.questState = body.querySelector('[data-ref="quest-state"]');
      ui.questHost = body.querySelector('[data-ref="quest-host"]');

      actions.append(DI7D.el('button', {
        class: 'btn', type: 'button', text: '刷新任务链',
        onclick: () => loadQuestDetail(false),
      }));

      ui.islandSelect.addEventListener('change', () => {
        openIsland(ui.islandSelect.value);
      });
      ui.questHost.addEventListener('click', onQuestPanelClick);
    },

    async enter() {
      // 每次进页面都重新读岛列表：#quest/<configId> 的参数由路由层放在 DI7D.params()，
      // 同页换参数时（A 岛任务 → B 岛任务）也要跟着换。
      try {
        await loadIslands();
      } catch (e) {
        ui.questState.textContent = '读取失败：' + e.message;
        DI7D.toast(e.message, 'err');
        return;
      }
      const want = paramQuestId();
      if (want && want !== state.viewId) {
        ui.islandSelect.value = want;
        state.viewId = want;
        const exists = state.list.some((is) => is.configId === want);
        if (!exists) state.viewId = state.current || (state.list[0] || {}).configId || '';
      }
      await openIsland(state.viewId);
    },

    leave() {
      // 切走就停轮询，后台继续拉任务视图没有意义。
      resetQuest();
    },
  });
})();
