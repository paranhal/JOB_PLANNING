// 95-257 새 업무 등록 공통 3블록(연결 대상 · 업무 구성 · 공동 작업)의 폼 상태.
// 각 유형 폼의 x-data 에 Object.assign 으로 합쳐 쓴다. 이름은 cmp 로 시작해 다른 상태와 겹치지 않는다.
(function (root) {
  'use strict';
  function equalLoads(n) {
    if (n <= 0) return [];
    var base = Math.floor(100 / n), out = [], sum = 0;
    for (var i = 0; i < n; i++) { out.push(base); sum += base; }
    out[n - 1] += 100 - sum;
    return out;
  }
  function wbCommonState(cfg) {
    cfg = cfg || {};
    return {
      cmpKindType: cfg.kind || '',
      cmpAllowSites: !!cfg.allowSites,
      cmpLt: cfg.lt || 'project',
      cmpKind: 'single',
      cmpPm: cfg.pm || 'day',
      cmpAuto: true,
      cmpSubs: [{ name: '', load: '', to: '' }, { name: '', load: '', to: '' }],
      cmpUsers: [], cmpUsersLoaded: false,
      cmpLocked: false, cmpLockName: '', cmpPid: '',
      cmpErr: '',
      cmpLoadUsers: function () {
        var self = this;
        if (this.cmpUsersLoaded) return;
        this.cmpUsersLoaded = true;
        fetch('/workboard/assignments/users', { credentials: 'same-origin', headers: { 'Accept': 'application/json', 'X-Requested-With': 'fetch' } })
          .then(function (r) { return r.ok ? r.json() : []; }).then(function (l) { self.cmpUsers = l || []; })
          .catch(function () { self.cmpUsersLoaded = false; });
      },
      cmpAddSub: function () {
        if (this.cmpSubs.length >= 50) return;
        this.cmpSubs.push({ name: '', load: '', to: '' });
        this.cmpLoadUsers();
        this.cmpApplyAuto();
      },
      cmpRemoveSub: function (i) { this.cmpSubs.splice(i, 1); this.cmpApplyAuto(); },
      // 자동 균등 배분이 켜져 있으면 입력을 잠그고 합이 100 이 되게 채운다(3개 → 33·33·34).
      cmpApplyAuto: function () {
        if (!this.cmpAuto) return;
        var l = equalLoads(this.cmpSubs.length);
        for (var i = 0; i < this.cmpSubs.length; i++) this.cmpSubs[i].load = String(l[i]);
      },
      cmpSetAuto: function (on) { this.cmpAuto = !!on; if (on) this.cmpApplyAuto(); },
      cmpLoadSum: function () {
        var s = 0;
        this.cmpSubs.forEach(function (r) { var v = parseFloat(r.load); if (!isNaN(v)) s += v; });
        return Math.round(s * 100) / 100;
      },
      cmpLoadOk: function () { return Math.abs(this.cmpLoadSum() - 100) < 0.01; },
      cmpSubsReady: function () {
        return this.cmpKind !== 'subs' || (this.cmpSubs.length > 0 && this.cmpSubs.every(function (r) { return (r.name || '').trim() !== ''; }) && (this.cmpAuto || this.cmpLoadOk()));
      },
      cmpPickProject: function (id) { this.cmpPid = id || ''; if (!this.cmpPid && this.cmpKind === 'sites') this.cmpKind = 'single'; },
      // 접수·방문 원본에 사업이 있으면 연결 대상을 잠그고 원본의 사업을 보여 준다.
      cmpCheckSource: function (sourceId) {
        var self = this;
        if (!this.cmpKindType || (this.cmpKindType !== 'as' && this.cmpKindType !== 'maintenance')) return;
        if (!sourceId) { this.cmpLocked = false; this.cmpLockName = ''; return; }
        fetch('/workboard/source-project?kind=' + encodeURIComponent(this.cmpKindType) + '&id=' + encodeURIComponent(sourceId), { credentials: 'same-origin', headers: { 'Accept': 'application/json' } })
          .then(function (r) { return r.ok ? r.json() : null; })
          .then(function (j) {
            self.cmpLocked = !!(j && j.project_id);
            self.cmpLockName = j && j.project_name ? j.project_name : '';
            if (self.cmpLocked) self.cmpLt = 'project';
          }).catch(function () {});
      },
      cmpGuide: function () {
        var multi = this.cmpPm === 'multi';
        if (this.cmpKind === 'sites') return multi ? '사이트마다 처리일을 기록합니다. 하루에 끝내지 못한 사이트는 대기 업무로 남습니다.' : '선택한 사이트를 하루에 처리합니다. 처리하지 못한 사이트는 대기 업무로 남습니다.';
        if (this.cmpKind === 'subs') return multi ? '하부 작업마다 부하량을 두고 일자별로 부분 완료를 기록합니다. 진행률이 갱신됩니다.' : '하부 작업에 부하량을 나누고 끝낸 것만 체크합니다. 못 끝낸 것은 연기(대기)합니다.';
        return multi ? '일자별 업무량(%)을 기록하고 부분 완료를 합니다. 진행률이 누적됩니다.' : '조치를 완료하거나 연기합니다. 연기하면 날짜 없는 대기 업무가 됩니다.';
      }
    };
  }
  if (typeof module !== 'undefined' && module.exports) module.exports = { wbCommonState: wbCommonState, equalLoads: equalLoads };
  root.wbCommonState = wbCommonState;
  root.wbEqualLoads = equalLoads;
})(typeof window !== 'undefined' ? window : globalThis);
