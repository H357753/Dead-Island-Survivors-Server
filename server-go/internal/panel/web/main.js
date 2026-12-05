/* 启动入口：页面模块先注册，这里再统一装配壳层与轮询。
   顺序由 index.html 的脚本顺序保证，boot 之前所有 DI7D.page 已就位。 */
'use strict';

(function () {
  function boot() {
    try {
      DI7D.boot();
    } catch (err) {
      // 壳层装配失败时至少把原因留在页面上，不然只剩白屏。
      // 详细信息也写进控制台：出问题的现场往往只剩这一条线索。
      console.error('面板启动失败', err);
      const main = document.getElementById('pages');
      main.innerHTML = '<div class="card"><h2>面板启动失败</h2>'
        + '<p class="hint"></p>'
        + '<p class="hint">按 F12 打开控制台可以看到详细报错。</p>'
        + '<button class="btn" type="button" onclick="location.reload()">刷新重试</button></div>';
      main.querySelector('.hint').textContent = err.message;
    }
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', boot);
  } else {
    boot();
  }
})();
