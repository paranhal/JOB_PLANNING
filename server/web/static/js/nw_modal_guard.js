/* 95-262 #10·#12: 「새 업무 등록」 모달 보호.
 * - 입력 내용 변경 감지(dirty), 열린 콤보·팝업 감지, 입력값 임시 보관(sessionStorage, 실패해도 동작), 복원.
 * - 저장 실패 메시지 변환(모달 안 표시용). 화면 이동 없이 입력값을 유지한다. */
(function () {
  var KEY = 'wb-new-work-draft-v1';
  var TTL = 24 * 3600 * 1000;

  function formOf(slot) {
    return slot ? slot.querySelector('form[action="/workboard/tasks"]') : null;
  }
  function visible(el) {
    return !!(el && (el.offsetParent || (el.getClientRects && el.getClientRects().length)));
  }
  // 사용자가 입력하는 칸만. hidden·버튼·파일·비밀번호는 제외한다.
  function snapshot(slot) {
    var out = {};
    var f = formOf(slot);
    if (!f) return out;
    Array.prototype.forEach.call(f.elements, function (el) {
      if (!el.name || el.disabled) return;
      var t = (el.type || '').toLowerCase();
      if (t === 'hidden' || t === 'submit' || t === 'button' || t === 'file' || t === 'reset' || t === 'password') return;
      if ((t === 'checkbox' || t === 'radio') && !el.checked) return;
      if (el.tagName === 'SELECT' && el.multiple) {
        Array.prototype.forEach.call(el.selectedOptions, function (o) { (out[el.name] = out[el.name] || []).push(o.value); });
        return;
      }
      (out[el.name] = out[el.name] || []).push(el.value);
    });
    return out;
  }
  function serialize(slot) { return JSON.stringify(snapshot(slot)); }
  function isDirty(slot, baseline) {
    if (baseline === null || baseline === undefined) return false;
    return serialize(slot) !== baseline;
  }
  // 열린 콤보·목록·담당자 선택 패널이 있으면 Esc 는 그것만 닫는다.
  function popupOpen(root) {
    if (!root) return false;
    if (root.querySelector('[aria-expanded="true"]')) return true;
    var els = root.querySelectorAll('[role="listbox"], [data-popup-panel]');
    for (var i = 0; i < els.length; i++) { if (visible(els[i])) return true; }
    return false;
  }
  function saveDraft(kind, slot, baseline) {
    if (baseline === null || baseline === undefined) return; // 아직 기준 전(폼 로딩 중)에는 보관본을 건드리지 않는다
    try {
      if (!isDirty(slot, baseline)) { sessionStorage.removeItem(KEY); return; }
      sessionStorage.setItem(KEY, JSON.stringify({ kind: kind, at: Date.now(), fields: snapshot(slot) }));
    } catch (e) { /* 저장 공간이 없거나 막혀 있어도 등록 동작은 그대로 */ }
  }
  function loadDraft() {
    try {
      var raw = sessionStorage.getItem(KEY);
      if (!raw) return null;
      var d = JSON.parse(raw);
      if (!d || !d.fields || !d.kind || (Date.now() - (d.at || 0)) > TTL) { sessionStorage.removeItem(KEY); return null; }
      return d;
    } catch (e) { return null; }
  }
  function clearDraft() { try { sessionStorage.removeItem(KEY); } catch (e) {} }
  function fire(el, type) { el.dispatchEvent(new Event(type, { bubbles: true })); }
  function restore(slot, fields) {
    var f = formOf(slot);
    if (!f || !fields) return;
    var idx = {};
    Array.prototype.forEach.call(f.elements, function (el) {
      if (!el.name || el.disabled || !(el.name in fields)) return;
      var t = (el.type || '').toLowerCase();
      if (t === 'hidden' || t === 'submit' || t === 'button' || t === 'file' || t === 'password') return;
      var vals = fields[el.name];
      if (t === 'checkbox' || t === 'radio') {
        var on = vals.indexOf(el.value) >= 0;
        if (el.checked !== on) { el.checked = on; fire(el, 'change'); }
        return;
      }
      var i = idx[el.name] || 0;
      idx[el.name] = i + 1;
      if (i < vals.length && el.value !== vals[i]) { el.value = vals[i]; fire(el, 'input'); fire(el, 'change'); }
    });
  }
  var MSG = {
    project_required: '사업을 선택해 주세요.',
    project_match: '이 업무는 사업명 매칭이 필요합니다. 사업을 선택한 뒤 진행하세요.',
    time: '업무 시작일과 시작·종료 시간을 입력해 주세요.',
    owner: '주담당을 선택하세요.',
    assignee_required: '담당자를 선택하세요.',
    date_order: '업무 종료일이 시작일보다 앞입니다.',
    due_date: '업무 종료일을 입력해 주세요.',
    due_undetermined: '날짜 미정인 경우 사유를 선택해 주세요.',
    task: '업무를 저장할 수 없습니다. 입력값을 확인하세요.',
    overlap: '같은 담당자의 시간이 겹칩니다. 다른 시각으로 배정해 주세요.',
    past: '지난 날짜는 수정할 수 없습니다.'
  };
  function errorMessage(code) {
    code = (code || '').trim();
    if (!code) return '저장하지 못했습니다.';
    if (MSG[code]) return MSG[code];
    // 코드가 아니라 문장이 온 경우(한글 포함)는 그대로 보여 준다.
    if (/[가-힣]/.test(code)) return code;
    return '저장하지 못했습니다. (' + code + ')';
  }
  window.NWGuard = {
    snapshot: snapshot, serialize: serialize, isDirty: isDirty, popupOpen: popupOpen,
    saveDraft: saveDraft, loadDraft: loadDraft, clearDraft: clearDraft, restore: restore, errorMessage: errorMessage
  };
})();
