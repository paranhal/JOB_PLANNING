// 95-278: 정기점검 캘린더 「연차 보기」 토글. 서버·DB 변경 없이 화면에서만 연차 블록을 숨긴다.
(function () {
  'use strict';
  var KEY = 'mnt.showLeaves';

  function readPref() {
    try {
      var v = window.localStorage.getItem(KEY);
      if (v === '0') return false;
    } catch (e) { /* 저장소 차단 → 기본값(보기) */ }
    return true;
  }

  function writePref(show) {
    try { window.localStorage.setItem(KEY, show ? '1' : '0'); } catch (e) { /* 무시 */ }
  }

  function apply(show) {
    var cal = document.getElementById('mnt_calendar');
    if (cal) cal.classList.toggle('mnt-hide-leaves', !show);
    var box = document.getElementById('mnt-leave-toggle');
    if (box) box.checked = show;
  }

  function restore() { apply(readPref()); }

  document.addEventListener('change', function (ev) {
    var t = ev.target;
    if (!t || t.id !== 'mnt-leave-toggle') return;
    writePref(!!t.checked);
    apply(!!t.checked);
  });
  document.addEventListener('DOMContentLoaded', restore);
  document.addEventListener('htmx:afterSwap', restore);
  window.MntLeaveToggle = { restore: restore, apply: apply };
  if (document.readyState !== 'loading') restore();
})();
