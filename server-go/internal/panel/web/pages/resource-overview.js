// 资源总览页：金币、钻石、可用工人 —— 三项都是**跨岛全局**的，与「哪座岛」无关。
//
// 拆页背景：原 `pages/resources.js` 一页里混了两种作用域的数据——
//   coins / gems / workers  → 写玩家全局账本（shop_bank.json / workers.json）
//   metal / survivors       → 写当前那座岛（islands_progress.json）
// 本页只留全局三项；按岛两项归「岛屿进度」页（那里 13 座岛逐行可改，是它的超集），
// 不再单设「岛屿资源」页——同一个值开两个编辑入口只会让人不知道改哪个才对。
//
// 数据口径完全没变：仍读 GET /api/values 与 GET /api/camps，仍写
//   PUT /api/values {coins,gems}          （只发本页改过的键）
//   PUT /api/camps/workers {count}
// 两条接口仍是**一次保存动作**完成，不会出现「改一个值要保存两次」。
'use strict';

(() => {
  let form = null;
  let state = null;
  let refs = null;

  function setStatus(text, tone) {
    refs.statusText.textContent = text;
    refs.statusDot.className = tone ? `dot ${tone}` : 'dot';
  }

  function setBusy(next) {
    state.busy = next;
    refs.reloadBtn.disabled = next;
  }

  // 改回原值必须撤销脏标记：否则用户只是点了几下，切页也会被拦下来确认。
  function onInput(key, input) {
    if (input.value === '') return;
    const n = Number(input.value);
    if (!Number.isInteger(n) || n < 0) return;
    const original = key === 'workers' ? state.workers : (state.values ? state.values[key] : 0);
    if (n === original) {
      form.delete(key);
      input.classList.remove('dirty');
    } else {
      form.set(key, n);
      input.classList.add('dirty');
    }
  }

  // 字段竖排：label 包住 input，点标题也能聚焦；落点用 em 保持单行等宽。
  function makeField(parent, label, hint, max) {
    const input = document.createElement('input');
    input.type = 'number';
    input.min = '0';
    input.step = '1';
    if (max !== undefined) input.max = String(max);
    parent.append(DI7D.el('label', { class: 'field' }, [
      DI7D.el('span', { class: 'field-label', text: label }),
      input,
      DI7D.el('em', { class: 'field-hint', text: hint }),
    ]));
    return input;
  }

  // 加载与保存成功后基准值都变了，旧的 dirty 高亮不再成立。
  function clearMarks() {
    for (const input of Object.values(refs.inputs)) input.classList.remove('dirty');
  }

  // 读取失败时不清脏值：用户未保存的输入还在输入框里，清掉等于丢数据。
  async function load() {
    if (state.busy) return;
    setBusy(true);
    setStatus('加载中…', 'off');
    try {
      const [v, c] = await Promise.all([
        DI7D.api('GET', '/api/values'),
        DI7D.api('GET', '/api/camps'),
      ]);
      state.values = v;
      state.workers = c.workers;
      form.clear();
      refs.inputs.coins.value = String(v.coins);
      refs.inputs.gems.value = String(v.gems);
      refs.inputs.workers.value = String(c.workers);
      clearMarks();
      setStatus('共 3 个值', 'on');
    } catch (e) {
      setStatus('读取失败：' + e.message, 'bad');
      DI7D.toast(e.message, 'err');
    } finally {
      setBusy(false);
    }
  }

  async function saveValues() {
    if (!form.count() || state.busy) return;
    const count = form.count();
    let ok = false;
    try {
      ok = await DI7D.confirm({
        title: '保存资源',
        body: `将保存 ${count} 项资源。保存前会自动留一份旧数据，改错了可以找回。继续？`,
        confirmText: '保存',
      });
    } catch (e) {
      DI7D.toast(e.message, 'err');
    }
    if (!ok) return;
    setBusy(true);
    try {
      // 只发本页改过的键：metal/survivors 归「岛屿进度」页管，
      // 这里全量发会把那页正在编辑的值一起覆盖掉。
      const patch = {};
      for (const key of ['coins', 'gems']) {
        if (form.has(key)) patch[key] = form.get(key);
      }
      if (Object.keys(patch).length) await DI7D.api('PUT', '/api/values', patch);
      if (form.has('workers')) await DI7D.api('PUT', '/api/camps/workers', { count: form.get('workers') });
      DI7D.toast('已保存，回到游戏刷新即可看到', 'ok');
    } catch (e) {
      DI7D.toast('写入失败：' + e.message, 'err');
      setBusy(false);
      return;
    }
    setBusy(false);
    await load();
  }

  DI7D.page({
    id: 'resource-overview',
    title: '资源总览',
    type: 'saves',
    group: '货币',
    icon: '◇',
    desc: '金币、钻石与可用工人，三项都在账号级生效，与在哪座岛无关',
    order: 50,
    hidden: true,

    async mount({ body, actions }) {
      form = DI7D.form.create('resource-overview');
      state = { values: null, workers: 0, busy: false };
      refs = { inputs: {} };

      const toolbar = document.createElement('div');
      toolbar.className = 'toolbar';
      toolbar.innerHTML = `
        <span class="status-line">
          <span class="dot off" data-ref="statusDot"></span>
          <span data-ref="statusText">加载中…</span>
        </span>
        <span class="spacer"></span>
      `;
      body.append(toolbar);
      refs.statusDot = toolbar.querySelector('[data-ref="statusDot"]');
      refs.statusText = toolbar.querySelector('[data-ref="statusText"]');

      const moneyGrid = DI7D.el('div', { class: 'form-grid' });
      const moneyCard = DI7D.el('section', { class: 'card' }, [
        DI7D.el('div', { class: 'card-head' }, [
          DI7D.el('h2', { text: '全局资源' }),
          DI7D.el('span', { class: 'spacer' }),
          DI7D.el('span', { class: 'card-sub', text: '账号级，不进任何一座岛' }),
        ]),
        moneyGrid,
        DI7D.el('p', {
          class: 'hint',
          text: '金币与钻石存在账号账本里，换岛也不变。钢铁与幸存者是按岛的，在「岛屿资源」页改。',
        }),
      ]);

      const workerGrid = DI7D.el('div', { class: 'form-grid' });
      const workerCard = DI7D.el('section', { class: 'card' }, [
        DI7D.el('div', { class: 'card-head' }, [
          DI7D.el('h2', { text: '工人' }),
        ]),
        workerGrid,
        DI7D.el('p', { class: 'hint', text: '工人决定你能同时开几个箱子。调大只是让你能同时开更多，已经建好的设施等级不会变。' }),
      ]);

      // 货币卡内容多、工人卡只有一项，等高网格会让工人卡下面空出约 120px，
      // 改用瀑布流让两列各自贴底。
      body.append(DI7D.el('div', { class: 'grid-masonry' }, [moneyCard, workerCard]));

      // hint 是字段下面那行小字。这里只写「这个值影响什么」，
      // 不写它存在哪个文件的哪个键——那是开发者的信息，改数的玩家用不上。
      for (const f of [
        { key: 'coins', label: '金币', hint: '升级武器与设施用' },
        { key: 'gems', label: '钻石', hint: '商店购买与加速用' },
      ]) {
        refs.inputs[f.key] = makeField(moneyGrid, f.label, f.hint);
        refs.inputs[f.key].addEventListener('input', () => onInput(f.key, refs.inputs[f.key]));
      }
      refs.inputs.workers = makeField(workerGrid, '可用工人', '同时能开几个箱子', 99);
      refs.inputs.workers.addEventListener('input', () => onInput('workers', refs.inputs.workers));

      body.append(DI7D.el('p', {
        class: 'hint',
        text: '保存后客户端下次刷新即可看到。',
      }));

      refs.reloadBtn = DI7D.el('button', { class: 'btn', type: 'button', text: '重新读取', onclick: () => load() });
      actions.append(refs.reloadBtn, form.button('保存改动', saveValues));
    },

    async enter() {
      await load();
    },
  });
})();
