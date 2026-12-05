// 配置表页的共用「同步到游戏」状态条。
//
// 为什么单独成文件：S2 把「平衡」拆成岛屿参数 / 升级花费 / 宝箱档位三页后，
// 「自动同步开关 + 同步状态 + 同步到游戏按钮」这套 gamedata 同步链路原本长在
// balance.js 里。它既不属于起始钢材、也不属于升级花费或宝箱档位——它是三页共同的
// 出口动作。三页各写一份就会出现三个「同步到游戏」按钮，且状态各自轮询、互相打架。
// 所以这里做成**一处实现、三页挂载**：每个页面拿到的是同一个组件的新实例，
// 但 DOM 里任何时刻只存在当前页的那一套。
//
// 组件边界：只负责渲染状态条与触发同步；脏值的收集与落盘由调用页面通过 saveDirty 回调提供
// （各页的 form 与 key 体系不同，不能塞进组件里）。
'use strict';

(() => {
  const D = window.DI7D;
  if (!D) throw new Error('gamedata-sync.js 必须在 core.js 之后加载');

  // 同步到游戏统一走通用入口：构建、重启、推送、冷启动都由服务端内核决定。
  const API_SYNC = '/api/gamedata/sync';
  // 通用数据同步接口：本组件只负责展示状态与开关，构建、推送、变更判定都在服务端。
  const API_GD_STATUS = '/api/gamedata/status';
  const API_GD_AUTO = '/api/gamedata/auto';

  /* 待同步项的中文名。悬停提示里列的是数据名，不是文件名——
     「islands.json 待同步」对改数的人没有意义，「岛屿配置待同步」才有。 */
  const SYNC_LABELS = {
    'islands.json': '岛屿配置',
    'islands_config.json': '玩法参数',
    'box_data.json': '箱子档位',
    'shop_data.json': '商店商品',
    'upgrade_costs.json': '升级花费',
    'achievements_data.json': '成就数据',
    'horde_templates.json': '尸群模板',
    'trap_build_costs.json': '陷阱造价',
    'consumables_data.json': '消耗品',
    'card_unlocks.json': '卡牌解锁',
    'island_roads.json': '岛屿道路',
  };

  function syncLabel(name) {
    return SYNC_LABELS[name] || String(name || '').replace(/\.json$/i, '');
  }

  // 同步状态压成一行：先看「要不要动手」，明细放进 title。
  function gdSummary(gd) {
    if (!gd) return '同步状态读取中…';
    const pending = gd.pending || [];
    const dev = gd.device || {};
    const parts = [pending.length ? `${pending.length} 项待同步` : '数据已同步'];
    if (!dev.adbOk) parts.push('没检测到手机');
    else if (dev.error) parts.push('手机未连接');
    else parts.push(dev.inSync ? '手机已是最新' : '手机还差一次推送');
    return parts.join(' · ');
  }

  /* mount(opts) 在页面 body 顶部插一条状态条，返回控制句柄。
     opts:
       onStatus(text, tone)  可选：把同步过程的进度同步给页面自己的状态栏
       saveDirty()           可选：同步前先把本页脏值落盘，返回 Promise；抛错则中止同步
       dirtyHint()           可选：返回「N 处改动」这类文案，塞进同步确认弹窗
       onDone()              可选：同步成功后重新读取本页数据
     返回 { root, ui, stop, isBusy, load, startPoll, setStatus, setBusy }。
     只用既有 class（toolbar / status-line / bulk-field / card-sub / risk-text / btn warn），
     不新增设计体系；页面靠 data-ref="syncBar" 定位它。 */
  function mountSyncBar(body, opts) {
    const o = opts || {};
    const root = document.createElement('div');
    root.className = 'toolbar';
    root.dataset.ref = 'syncBar';
    root.innerHTML = `
      <span class="status-line hide" data-ref="syncLine">
        <span class="dot off" data-ref="syncDot"></span>
        <span data-ref="syncStatus"></span>
      </span>
      <span class="spacer"></span>
      <label class="bulk-field" title="数据文件一变就自动构建并推送到设备，不需要点「同步到游戏」">
        <input type="checkbox" data-ref="gdAuto" checked> 自动同步
      </label>
      <span class="card-sub" data-ref="gdText">同步状态读取中…</span>
      <span class="risk-text">「同步到游戏」一键保存并重启服务端、打包客户端资产、推送设备、冷启动</span>
      <button class="btn warn" type="button" data-ref="syncBtn">同步到游戏</button>
    `;
    const ui = {
      root,
      line: root.querySelector('[data-ref="syncLine"]'),
      dot: root.querySelector('[data-ref="syncDot"]'),
      status: root.querySelector('[data-ref="syncStatus"]'),
      auto: root.querySelector('[data-ref="gdAuto"]'),
      text: root.querySelector('[data-ref="gdText"]'),
      btn: root.querySelector('[data-ref="syncBtn"]'),
    };
    (body).append(root);

    let gd = null;
    let timer = null;
    let busy = false;

    // 这一行只服务「正在同步」的过程：平时藏起来，避免与页面自己的状态行
    // 各说一句、又长期停在「加载中…」这种没有意义的初始文案上。
    function setStatus(text, tone) {
      ui.status.textContent = text;
      ui.dot.className = tone ? `dot ${tone}` : 'dot';
      ui.line.classList.toggle('hide', !text);
      if (o.onStatus) o.onStatus(text, tone);
    }

    function setSyncing(next) {
      ui.btn.textContent = next ? '同步中…' : '同步到游戏';
    }

    function setBusy(next) {
      busy = next;
      ui.btn.disabled = next;
    }

    async function loadGamedata() {
      try {
        gd = await D.api('GET', API_GD_STATUS);
        ui.text.textContent = gdSummary(gd);
        const pending = (gd.pending || []).map(syncLabel);
        ui.text.title = pending.length ? pending.join('\n') : '没有待同步的数据';
        if (ui.auto) ui.auto.checked = !!gd.auto;
      } catch (e) {
        ui.text.textContent = '同步状态读取失败：' + e.message;
      }
    }
    // 轮询只为读状态，不触发写操作；离开页面必须停掉，否则切走后还在打接口。
    function startPoll() {
      stop();
      timer = setInterval(loadGamedata, 5000);
    }

    function stop() {
      if (timer) {
        clearInterval(timer);
        timer = null;
      }
    }

    ui.auto.addEventListener('change', async () => {
      const on = ui.auto.checked;
      try {
        await D.api('PUT', API_GD_AUTO, { auto: on });
        D.toast(on ? '自动同步已开启' : '自动同步已关闭', 'ok');
      } catch (e) {
        // 接口失败要把开关拨回去，否则界面显示的是一份没生效的状态。
        ui.auto.checked = !on;
        D.toast('切换自动同步失败：' + e.message, 'err');
      }
    });

    ui.btn.addEventListener('click', async () => {
      if (busy) return;
      const dirtyText = o.dirtyHint ? o.dirtyHint() : '';
      const body = dirtyText
        ? `将先保存 ${dirtyText}，然后重启服务端、打包客户端资产并推送到设备、冷启动客户端。耗时约几十秒，请勿重复点击。`
        : '将重启服务端、打包客户端资产并推送到设备、冷启动客户端。耗时约几十秒，请勿重复点击。';
      setBusy(true);
      let ok = false;
      try {
        ok = await D.confirm({
          title: '同步到游戏',
          body,
          confirmText: '开始同步',
          danger: true,
        });
      } catch (e) {
        D.toast(e.message, 'err');
      }
      if (!ok) {
        setBusy(false);
        return;
      }
      if (o.saveDirty) {
        try {
          // 同步会重启服务端，脏改动必须先落盘，否则新值会随重启丢失。
          await o.saveDirty();
        } catch (e) {
          D.toast(`写入失败：${e.message}`, 'err');
          setBusy(false);
          return;
        }
      }
      setSyncing(true);
      setStatus('正在同步到游戏…', 'off');
      let failed = false;
      try {
        const result = (await D.api('POST', API_SYNC, { force: true })) || {};
        D.toast('同步完成：' + (result.steps || []).join(' → '), 'ok');
        setStatus('已同步到游戏', 'on');
      } catch (e) {
        failed = true;
        D.toast('同步失败：' + e.message, 'err');
        setStatus('同步失败：' + e.message, 'bad');
      }
      setSyncing(false);
      setBusy(false);
      // 同步过程中服务端重启过，重新读取一遍避免界面停留在旧值。
      if (!failed) {
        if (o.onDone) await o.onDone();
        await loadGamedata();
      }
    });

    return {
      root,
      ui,
      setStatus,
      setBusy,
      load: loadGamedata,
      startPoll,
      stop,
      isBusy: () => busy,
    };
  }

  D.components = D.components || {};
  D.components.gamedataSync = { mount: mountSyncBar };
})();
