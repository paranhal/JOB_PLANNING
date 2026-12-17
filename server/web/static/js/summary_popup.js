// 95-283: 업무 관리 요약 — 건수 클릭 → 업무 목록 팝업(1단계) → 업무 상세 iframe 팝업(2단계).
// 닫기는 항상 맨 위 팝업부터. 목록 팝업의 스크롤은 상세를 닫아도 유지되고, 요약 화면은 리로드하지 않는다.
(function () {
  "use strict";
  var detail = document.querySelector("[data-summary-detail]");
  if (!detail) return;
  var frame = detail.querySelector("[data-summary-frame]");
  var loading = detail.querySelector("[data-summary-loading]");
  var titleEl = detail.querySelector("[data-summary-detail-title]");
  var fullOpen = detail.querySelector("[data-summary-fullopen]");
  var listOpen = null;   // 열린 1단계 팝업
  var listOpener = null; // 1단계를 연 버튼(포커스 복귀용)
  var detailOpener = null; // 2단계를 연 링크

  function lockScroll(on) {
    document.body.classList.toggle("overflow-hidden", on);
  }
  function show(el) { el.classList.remove("hidden"); el.classList.add("flex"); }
  function hide(el) { el.classList.add("hidden"); el.classList.remove("flex"); }

  function openList(key, btn) {
    var pop = document.querySelector('[data-summary-pop="' + key + '"]');
    if (!pop) return;
    listOpen = pop;
    listOpener = btn;
    show(pop);
    lockScroll(true);
    var close = pop.querySelector("[data-summary-close]");
    if (close) close.focus();
  }
  function closeList() {
    if (!listOpen) return;
    hide(listOpen);
    listOpen = null;
    lockScroll(false);
    if (listOpener && listOpener.focus) listOpener.focus();
    listOpener = null;
  }
  function openDetail(a) {
    var src = a.getAttribute("data-embed");
    detailOpener = a;
    titleEl.textContent = a.getAttribute("data-title") || a.textContent;
    fullOpen.setAttribute("href", a.getAttribute("href") || "#");
    loading.classList.remove("hidden");
    frame.classList.add("hidden");
    frame.onload = function () {
      loading.classList.add("hidden");
      frame.classList.remove("hidden");
    };
    frame.setAttribute("src", src);
    show(detail);
    var close = detail.querySelector("[data-summary-detail-close]");
    if (close) close.focus();
  }
  function closeDetail() {
    if (detail.classList.contains("hidden")) return;
    frame.onload = null;
    frame.setAttribute("src", "about:blank");
    frame.removeAttribute("src");
    hide(detail);
    if (detailOpener && detailOpener.focus) detailOpener.focus();
    detailOpener = null;
  }

  document.addEventListener("click", function (e) {
    var t = e.target;
    var open = t.closest && t.closest("[data-summary-open]");
    if (open) { e.preventDefault(); openList(open.getAttribute("data-summary-open"), open); return; }
    var link = t.closest && t.closest("[data-summary-link]");
    if (link) {
      if (!link.getAttribute("data-embed")) return; // embed 미지원이면 기본 이동(새 탭)
      e.preventDefault();
      openDetail(link);
      return;
    }
    if (t.closest && t.closest("[data-summary-detail-close]")) { closeDetail(); return; }
    if (t.closest && t.closest("[data-summary-close]")) { closeList(); return; }
    if (t === detail) { closeDetail(); return; }                 // 상세 배경
    if (listOpen && t === listOpen && detail.classList.contains("hidden")) closeList(); // 목록 배경
  });
  document.addEventListener("keydown", function (e) {
    if (e.key !== "Escape") return;
    if (!detail.classList.contains("hidden")) { e.preventDefault(); closeDetail(); return; }
    if (listOpen) { e.preventDefault(); closeList(); }
  });
})();
