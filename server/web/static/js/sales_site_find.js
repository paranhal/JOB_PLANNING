// 95-258 활동 등록 폼의 「방문 사이트」 검색 선택. 사업의 사이트가 많을 때(목록 select 대신) 이름으로 찾아 고른다.
(function (root) {
  'use strict';
  function salesSiteFind(salesId) {
    return {
      salesId: salesId, q: '', val: '', label: '', results: [], open: false, loading: false, _t: null,
      find: function () {
        var self = this, q = (this.q || '').trim();
        clearTimeout(this._t);
        if (q.length < 1) { this.results = []; return; }
        this._t = setTimeout(function () {
          self.loading = true;
          fetch('/sales/' + encodeURIComponent(self.salesId) + '/sites/find?q=' + encodeURIComponent(q), { credentials: 'same-origin', headers: { 'Accept': 'application/json' } })
            .then(function (r) { return r.ok ? r.json() : []; }).then(function (l) { self.results = l || []; self.open = true; })
            .catch(function () { self.results = []; }).then(function () { self.loading = false; });
        }, 250);
      },
      choose: function (s) { this.val = s.id; this.label = s.name; this.q = ''; this.results = []; this.open = false; this.$refs.v.value = s.id; },
      clear: function () { this.val = ''; this.label = ''; this.$refs.v.value = ''; },
      // 수정 화면이 값을 채울 때(setField 가 hidden 값만 바꾼다) 이름을 불러 표시한다.
      onSet: function (id) {
        var self = this;
        this.val = id || ''; this.label = '';
        if (!id) return;
        fetch('/sales/' + encodeURIComponent(this.salesId) + '/sites/find?id=' + encodeURIComponent(id), { credentials: 'same-origin', headers: { 'Accept': 'application/json' } })
          .then(function (r) { return r.ok ? r.json() : []; }).then(function (l) { if (l && l[0]) self.label = l[0].name; }).catch(function () {});
      }
    };
  }
  if (typeof module !== 'undefined' && module.exports) module.exports = { salesSiteFind: salesSiteFind };
  root.salesSiteFind = salesSiteFind;
})(typeof window !== 'undefined' ? window : globalThis);
