(function (root) {
  function siteMultiPicker(opts) {
    opts = opts || {};
    return {
      sites: opts.sites || [],
      q: '',
      cands: [],
      hi: 0,
      hint: opts.hint || '학교·기관명을 2글자 이상 입력',
      projectId: opts.projectId || '',
      // 95-182 수행 구조 사업에서 하부 업무를 고른 뒤에는 사업 전체 검색을 끄고 하부 업무 사이트만 고른다.
      pkgMode: false,
      searchUrl: opts.searchUrl || '/workboard/work-sites/search',
      // 95-258: max 0 이면 상한 없음(일괄 선택 모드). 값이 없으면 종전처럼 20.
      maxSites: opts.max === 0 ? Infinity : (opts.max || 20),
      bulk: !!opts.bulk,
      browseUrl: opts.browseUrl || '/workboard/sites/browse',
      bIndustries: [{ key: '', label: '전체' }, { key: '공공기관', label: '공공기관' }, { key: '학교', label: '학교' }, { key: '도서관', label: '도서관' }, { key: '민간', label: '민간업체' }],
      bIndustry: '', bSido: '', bSigungu: '', bQ: '', bPage: 1, bPageSize: 50, bTotal: 0, bItems: [], bRegions: [],
      bLoading: false, bErr: '', bHint: '구분이나 시도를 고르거나 2글자 이상 검색하세요',
      selOpen: false, selPage: 1, selPageSize: 100, _bSeq: 0, _bTimer: null, _idx: null, _idxRef: null, _idxLen: -1,
      extraKey: opts.extraKey || '',
      idName: opts.idName || 'site_id',
      extraName: opts.extraName || '',
      excludeId: opts.excludeId || '',
      removeSite: function (id) {
        this.sites = (this.sites || []).filter(function (s) { return s.site_id !== id; });
        if (typeof this.$dispatch === 'function') {
          this.$dispatch('sites-changed', { ids: (this.sites || []).map(function (s) { return s.site_id; }).filter(Boolean) });
        }
      },
      move: function (d) {
        var n = (this.cands || []).length;
        if (!n) { this.hi = 0; return; }
        this.hi = (this.hi + d + n) % n;
      },
      closeCands: function () {
        this.cands = [];
        this.hi = 0;
      },
      pickHighlight: function () {
        var list = this.cands || [];
        if (!list.length) return;
        var i = this.hi;
        if (i < 0 || i >= list.length) i = 0;
        this.pick(list[i]);
      },
      onEnter: function (ev) {
        if (ev && ev.preventDefault) ev.preventDefault();
        this.pickHighlight();
      },
      focusSearch: function () {
        var self = this;
        var go = function () {
          var el = self.$refs && self.$refs.siteQ;
          if (el && el.focus) el.focus();
        };
        if (this.$nextTick) this.$nextTick(go);
        else go();
      },
      pick: function (s) {
        if (!s || !s.site_id) return;
        if (this.excludeId && s.site_id === this.excludeId) return;
        if ((this.sites || []).find(function (x) { return x.site_id === s.site_id; })) return;
        if ((this.sites || []).length >= this.maxSites) {
          this.hint = '사이트는 최대 ' + this.maxSites + '곳입니다';
          return;
        }
        var row = Object.assign({}, s);
        if (this.extraKey && row[this.extraKey] == null) row[this.extraKey] = '';
        this.sites = (this.sites || []).concat([row]);
        this.q = '';
        this.cands = [];
        this.hi = 0;
        this.focusSearch();
        if (typeof this.$dispatch === 'function') {
          this.$dispatch('sites-changed', { ids: (this.sites || []).map(function (x) { return x.site_id; }).filter(Boolean) });
        }
      },
      refreshBadges: function () {
        if (this.bulk) return Promise.resolve();
        var ids = (this.sites || []).map(function (s) { return s.site_id; }).filter(Boolean);
        if (!ids.length) return Promise.resolve();
        var url = this.searchUrl + (this.searchUrl.indexOf('?') >= 0 ? '&' : '?') +
          'project_id=' + encodeURIComponent(this.projectId || '') +
          '&selected=' + encodeURIComponent(ids.join(','));
        var self = this;
        if (typeof fetch !== 'function') return Promise.resolve();
        return fetch(url, { credentials: 'same-origin' }).then(function (r) { return r.json(); }).then(function (j) {
          var hit = {};
          (j || []).forEach(function (h) { hit[h.site_id] = !!h.on_project; });
          self.sites = (self.sites || []).map(function (s) {
            return Object.assign({}, s, { on_project: !!hit[s.site_id] });
          });
        }).catch(function () {});
      },
      // ── 95-258 일괄 선택(고객 구분·시도·시군구·검색어, 쪽 단위 목록, 조회 결과 전체 선택) ──
      csv: function () { return (this.sites || []).map(function (s) { return s.site_id; }).filter(Boolean).join(','); },
      count: function () { return (this.sites || []).length; },
      bCanSearch: function () { return !!(this.projectId || this.bIndustry || this.bSido || this.bSigungu || (this.bQ || '').trim().length >= 2); },
      bPages: function () { return Math.max(1, Math.ceil(this.bTotal / this.bPageSize)); },
      bSigunguList: function () { var s = this.bSido, r = (this.bRegions || []).find(function (x) { return x.sido === s; }); return r ? r.sigungu : []; },
      bLabel: function (v) { return v === '__none__' ? '(지역 미지정)' : v; },
      bSetIndustry: function (k) { this.bIndustry = k; this.bSido = ''; this.bSigungu = ''; this.bPage = 1; this.bRun(); },
      bSetSido: function (v) { this.bSido = v; this.bSigungu = ''; this.bPage = 1; this.bRun(); },
      bSetSigungu: function (v) { this.bSigungu = v; this.bPage = 1; this.bRun(); },
      bOnQuery: function () { var self = this; clearTimeout(this._bTimer); this._bTimer = setTimeout(function () { self.bPage = 1; self.bRun(); }, 250); },
      bGo: function (p) { if (p < 1 || p > this.bPages()) return; this.bPage = p; this.bRun(); },
      bParams: function (extra) {
        var u = new URLSearchParams();
        if (this.projectId) u.set('project_id', this.projectId);
        if (this.bIndustry) u.set('industry', this.bIndustry);
        if (this.bSido) u.set('sido', this.bSido);
        if (this.bSigungu) u.set('sigungu', this.bSigungu);
        if ((this.bQ || '').trim()) u.set('q', this.bQ.trim());
        Object.keys(extra || {}).forEach(function (k) { u.set(k, extra[k]); });
        return u.toString();
      },
      bRun: function () {
        var self = this, seq = ++this._bSeq;
        this.bErr = '';
        if (!this.bCanSearch()) { this.bItems = []; this.bTotal = 0; this.bRegions = []; this.bHint = '구분이나 시도를 고르거나 2글자 이상 검색하세요'; return Promise.resolve(); }
        this.bLoading = true;
        return fetch(this.browseUrl + '?' + this.bParams({ page: this.bPage, page_size: this.bPageSize }), { credentials: 'same-origin', headers: { 'Accept': 'application/json' } })
          .then(function (r) { if (!r.ok) throw new Error('load'); return r.json(); })
          .then(function (j) {
            if (seq !== self._bSeq) return;
            self.bItems = j.items || []; self.bTotal = j.total || 0; self.bRegions = j.regions || [];
            self.bHint = self.bTotal ? '' : (self.projectId ? '이 사업에 등록된 사이트가 없습니다' : '조건에 맞는 사이트가 없습니다');
          }).catch(function () { if (seq === self._bSeq) { self.bErr = '목록을 불러오지 못했습니다. 다시 시도하세요'; self.bItems = []; self.bTotal = 0; } })
          .then(function () { if (seq === self._bSeq) self.bLoading = false; });
      },
      // 선택 여부를 O(1)로 보려고 sites 배열이 바뀔 때만 색인을 다시 만든다(다른 구성요소가 sites 를 통째로 바꿔도 맞는다).
      bSet: function () {
        if (this._idx && this._idxRef === this.sites && this._idxLen === (this.sites || []).length) return this._idx;
        var m = {}; (this.sites || []).forEach(function (s) { m[s.site_id] = true; });
        this._idx = m; this._idxRef = this.sites; this._idxLen = (this.sites || []).length;
        return m;
      },
      bIsPicked: function (id) { return !!this.bSet()[id]; },
      bNorm: function (it) { return { site_id: it.site_id || it.id, site_name: it.site_name || it.name, parent_name: it.parent_name || '', region: it.region || '', on_project: !!this.projectId }; },
      pickMany: function (list) {
        var have = Object.assign({}, this.bSet()), add = [], self = this;
        (list || []).forEach(function (it) {
          var r = self.bNorm(it);
          if (!r.site_id || have[r.site_id] || (self.excludeId && r.site_id === self.excludeId)) return;
          if ((self.sites || []).length + add.length >= self.maxSites) return;
          have[r.site_id] = true; add.push(r);
        });
        if (!add.length) return 0;
        this.sites = (this.sites || []).concat(add);
        if (typeof this.$dispatch === 'function') this.$dispatch('sites-changed', { ids: this.sites.map(function (x) { return x.site_id; }).filter(Boolean) });
        return add.length;
      },
      bToggle: function (it) { var id = it.id; if (this.bIsPicked(id)) this.removeSite(id); else this.pickMany([it]); },
      bSelectPage: function () { this.pickMany(this.bItems); },
      bPageAllPicked: function () { var self = this; return (this.bItems || []).length > 0 && this.bItems.every(function (it) { return self.bIsPicked(it.id); }); },
      bSelectAll: function () {
        var self = this;
        if (!this.bCanSearch() || !this.bTotal) return Promise.resolve();
        this.bLoading = true; this.bErr = '';
        return fetch(this.browseUrl + '?' + this.bParams({ ids_only: '1' }), { credentials: 'same-origin', headers: { 'Accept': 'application/json' } })
          .then(function (r) { if (!r.ok) throw new Error('load'); return r.json(); })
          .then(function (j) { self.pickMany(j.ids || []); })
          .catch(function () { self.bErr = '전체 선택에 실패했습니다. 다시 시도하세요'; })
          .then(function () { self.bLoading = false; });
      },
      bClearAll: function () {
        this.sites = []; this.selPage = 1;
        if (typeof this.$dispatch === 'function') this.$dispatch('sites-changed', { ids: [] });
      },
      selPreview: function () { return (this.sites || []).slice(0, 20); },
      selPages: function () { return Math.max(1, Math.ceil((this.sites || []).length / this.selPageSize)); },
      selSlice: function () { var a = (this.selPage - 1) * this.selPageSize; return (this.sites || []).slice(a, a + this.selPageSize); },
      selGo: function (p) { if (p >= 1 && p <= this.selPages()) this.selPage = p; },
      search: function () {
        if (this.bulk) { this.bPage = 1; return this.bRun(); }
        var q = (this.q || '').trim();
        if (q.length < 2) {
          this.cands = [];
          this.hi = 0;
          this.hint = '학교·기관명을 2글자 이상 입력';
          return Promise.resolve();
        }
        var url = this.searchUrl + (this.searchUrl.indexOf('?') >= 0 ? '&' : '?') +
          'q=' + encodeURIComponent(q) +
          '&project_id=' + encodeURIComponent(this.projectId || '');
        if (this.excludeId) url += '&exclude=' + encodeURIComponent(this.excludeId);
        var self = this;
        var taken = (this.sites || []).map(function (s) { return s.site_id; });
        if (typeof fetch !== 'function') return Promise.resolve();
        return fetch(url, { credentials: 'same-origin' }).then(function (r) { return r.json(); }).then(function (j) {
          self.cands = (j || []).filter(function (s) {
            return taken.indexOf(s.site_id) < 0 && s.site_id !== self.excludeId;
          });
          self.hi = 0;
          self.hint = self.cands.length ? '' : '해당하는 사이트가 없습니다';
        }).catch(function () {
          self.cands = [];
          self.hint = '';
        });
      }
    };
  }
  if (typeof module !== 'undefined' && module.exports) {
    module.exports = { siteMultiPicker: siteMultiPicker };
  }
  root.siteMultiPicker = siteMultiPicker;
})(typeof window !== 'undefined' ? window : globalThis);
