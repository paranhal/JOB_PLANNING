// 95-258 사이트 일괄 선택기. 고객 구분 → 시도 → 시군구 → 검색어로 걸러 여러 곳을 한 번에 고른다.
// 영업 사업 등록과 영업 상세 「사이트 추가」가 같이 쓴다. 선택한 ID 는 쉼표로 이은 하나의 필드로 보낸다(폼 항목 수 한도 회피).
(function (root) {
  'use strict';
  var INDUSTRIES = [
    { key: '', label: '전체' }, { key: '공공기관', label: '공공기관' }, { key: '학교', label: '학교' },
    { key: '도서관', label: '도서관' }, { key: '민간', label: '민간업체' }
  ];
  function siteBulkPicker(opts) {
    opts = opts || {};
    return {
      url: opts.url || '/sales/sites/browse',
      fieldName: opts.fieldName || 'sales_site_ids',
      excludeSalesId: opts.excludeSalesId || '',
      pageSize: opts.pageSize || 50,
      industries: INDUSTRIES,
      industry: '', sido: '', sigungu: '', q: '',
      page: 1, total: 0, items: [], regions: [],
      loading: false, err: '', hint: '구분이나 시도를 고르거나 2글자 이상 검색하세요',
      selected: {}, order: [], selOpen: false, selPage: 1, selPageSize: 100,
      _seq: 0, _timer: null,
      csv: function () { return this.order.join(','); },
      count: function () { return this.order.length; },
      canSearch: function () { return !!(this.industry || this.sido || this.sigungu || (this.q || '').trim().length >= 2); },
      pages: function () { return Math.max(1, Math.ceil(this.total / this.pageSize)); },
      sigunguList: function () {
        var s = this.sido, r = (this.regions || []).find(function (x) { return x.sido === s; });
        return r ? r.sigungu : [];
      },
      label: function (v) { return v === '__none__' ? '(지역 미지정)' : v; },
      setIndustry: function (k) { this.industry = k; this.sido = ''; this.sigungu = ''; this.page = 1; this.run(); },
      setSido: function (v) { this.sido = v; this.sigungu = ''; this.page = 1; this.run(); },
      setSigungu: function (v) { this.sigungu = v; this.page = 1; this.run(); },
      onQuery: function () { var self = this; clearTimeout(this._timer); this._timer = setTimeout(function () { self.page = 1; self.run(); }, 250); },
      goPage: function (p) { if (p < 1 || p > this.pages()) return; this.page = p; this.run(); },
      params: function (extra) {
        var u = new URLSearchParams();
        if (this.industry) u.set('industry', this.industry);
        if (this.sido) u.set('sido', this.sido);
        if (this.sigungu) u.set('sigungu', this.sigungu);
        if ((this.q || '').trim()) u.set('q', this.q.trim());
        if (this.excludeSalesId) u.set('exclude_sales_id', this.excludeSalesId);
        Object.keys(extra || {}).forEach(function (k) { u.set(k, extra[k]); });
        return u.toString();
      },
      run: function () {
        var self = this, seq = ++this._seq;
        this.err = '';
        if (!this.canSearch()) { this.items = []; this.total = 0; this.regions = []; this.hint = '구분이나 시도를 고르거나 2글자 이상 검색하세요'; return Promise.resolve(); }
        this.loading = true;
        return fetch(this.url + '?' + this.params({ page: this.page, page_size: this.pageSize }), { credentials: 'same-origin', headers: { 'Accept': 'application/json' } })
          .then(function (r) { if (!r.ok) throw new Error('load'); return r.json(); })
          .then(function (j) {
            if (seq !== self._seq) return;
            self.items = j.items || []; self.total = j.total || 0; self.regions = j.regions || [];
            self.hint = self.total ? '' : '조건에 맞는 사이트가 없습니다';
          }).catch(function () { if (seq === self._seq) { self.err = '목록을 불러오지 못했습니다. 다시 시도하세요'; self.items = []; self.total = 0; } })
          .then(function () { if (seq === self._seq) self.loading = false; });
      },
      isPicked: function (id) { return !!this.selected[id]; },
      pick: function (it) {
        if (!it || it.registered || this.selected[it.id]) return;
        this.selected[it.id] = { id: it.id, name: it.name, parent_name: it.parent_name || '', region: it.region || '' };
        this.order.push(it.id);
      },
      unpick: function (id) {
        if (!this.selected[id]) return;
        delete this.selected[id];
        this.order = this.order.filter(function (x) { return x !== id; });
        if ((this.selPage - 1) * this.selPageSize >= this.order.length) this.selPage = Math.max(1, this.selPage - 1);
      },
      toggle: function (it) { if (this.isPicked(it.id)) this.unpick(it.id); else this.pick(it); },
      selectPage: function () { var self = this; (this.items || []).forEach(function (it) { self.pick(it); }); },
      pageAllPicked: function () { var self = this; var avail = (this.items || []).filter(function (it) { return !it.registered; }); return avail.length > 0 && avail.every(function (it) { return self.isPicked(it.id); }); },
      // 조회 결과 전체(모든 쪽)를 서버에서 ID 목록으로 받아 선택한다.
      selectAll: function () {
        var self = this;
        if (!this.canSearch() || !this.total) return Promise.resolve();
        this.loading = true; this.err = '';
        return fetch(this.url + '?' + this.params({ ids_only: '1' }), { credentials: 'same-origin', headers: { 'Accept': 'application/json' } })
          .then(function (r) { if (!r.ok) throw new Error('load'); return r.json(); })
          .then(function (j) { (j.ids || []).forEach(function (it) { self.pick(it); }); })
          .catch(function () { self.err = '전체 선택에 실패했습니다. 다시 시도하세요'; })
          .then(function () { self.loading = false; });
      },
      clearAll: function () { this.selected = {}; this.order = []; this.selPage = 1; },
      selPreview: function () { return this.order.slice(0, 20).map(function (id) { return this.selected[id]; }, this); },
      selPages: function () { return Math.max(1, Math.ceil(this.order.length / this.selPageSize)); },
      selSlice: function () { var a = (this.selPage - 1) * this.selPageSize; return this.order.slice(a, a + this.selPageSize).map(function (id) { return this.selected[id]; }, this); },
      selGo: function (p) { if (p >= 1 && p <= this.selPages()) this.selPage = p; }
    };
  }
  if (typeof module !== 'undefined' && module.exports) module.exports = { siteBulkPicker: siteBulkPicker };
  root.siteBulkPicker = siteBulkPicker;
})(typeof window !== 'undefined' ? window : globalThis);
