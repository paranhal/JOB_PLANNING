// 95-264 수행 구조 작업 계획의 대상 사이트 선택. 사업에 등록된 사이트(수백 곳 이상)를 이름으로 찾아 체크한다.
// 선택 값은 hidden plan_site_ids(쉼표)로 보낸다. 목록은 페이지의 #plan-site-options JSON 한 곳에서 읽는다.
(function (root) {
  'use strict';
  function readOptions() {
    var el = typeof document !== 'undefined' && document.getElementById('plan-site-options');
    if (!el) return [];
    try { return JSON.parse(el.textContent || '[]') || []; } catch (e) { return []; }
  }
  function salesPlanSitePicker(initialCSV) {
    var init = (initialCSV || '').split(',').map(function (s) { return s.trim(); }).filter(Boolean);
    return {
      q: '', limit: 100, all: readOptions(), sel: new Set(init),
      filtered: function () {
        var q = (this.q || '').trim().toLowerCase();
        if (!q) return this.all;
        return this.all.filter(function (s) { return (s.name || '').toLowerCase().indexOf(q) >= 0; });
      },
      shown: function () { return this.filtered().slice(0, this.limit); },
      toggle: function (id) { var n = new Set(this.sel); if (n.has(id)) n.delete(id); else n.add(id); this.sel = n; },
      selectFiltered: function () { var n = new Set(this.sel); this.filtered().forEach(function (s) { n.add(s.id); }); this.sel = n; },
      clearAll: function () { this.sel = new Set(); }
    };
  }
  root.salesPlanSitePicker = salesPlanSitePicker;
  if (typeof module !== 'undefined' && module.exports) module.exports = { salesPlanSitePicker: salesPlanSitePicker };
})(typeof window !== 'undefined' ? window : globalThis);
