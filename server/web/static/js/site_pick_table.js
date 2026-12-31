// 95-294 공통 선택 표: 검색(초성)·보이는 것 모두·선택 수.
(function () {
  var CHO = "ㄱㄲㄴㄷㄸㄹㅁㅂㅃㅅㅆㅇㅈㅉㅊㅋㅌㅍㅎ";
  function initials(s) {
    var out = "";
    for (var i = 0; i < s.length; i++) {
      var c = s.charCodeAt(i) - 0xac00;
      out += c >= 0 && c <= 11171 ? CHO.charAt(Math.floor(c / 588)) : s.charAt(i);
    }
    return out;
  }
  function matches(text, q) {
    text = text.toLowerCase().replace(/\s+/g, "");
    q = q.toLowerCase().replace(/\s+/g, "");
    if (!q) return true;
    return text.indexOf(q) >= 0 || initials(text).indexOf(q) >= 0;
  }
  function setup(box) {
    var rows = Array.prototype.slice.call(box.querySelectorAll("[data-pick-row]"));
    var all = box.querySelector("[data-pick-all]");
    var count = box.querySelector("[data-pick-count]");
    function boxes(visibleOnly) {
      return rows.filter(function (r) { return !visibleOnly || !r.hidden; })
        .map(function (r) { return r.querySelector("td:first-child input[type=checkbox]"); })
        .filter(function (c) { return c && !c.disabled; });
    }
    function update() {
      var n = boxes(false).filter(function (c) { return c.checked; }).length;
      count.textContent = "선택 " + n + (box.getAttribute("data-unit") || "건");
      var vis = boxes(true);
      all.checked = vis.length > 0 && vis.every(function (c) { return c.checked; });
      var form = box.closest("form");
      if (form) form.querySelectorAll("[data-pick-total]").forEach(function (el) { el.textContent = n; });
    }
    box.querySelector("[data-pick-q]").addEventListener("input", function (e) {
      rows.forEach(function (r) { r.hidden = !matches(r.textContent, e.target.value); });
      update();
    });
    all.addEventListener("change", function () {
      boxes(true).forEach(function (c) { c.checked = all.checked; });
      update();
    });
    box.addEventListener("change", function (e) { if (e.target !== all) update(); });
    update();
  }
  document.querySelectorAll("[data-pick-table]").forEach(setup);
  // 「선택 N곳 가져오기」: 사업별 곳수를 확인한다.
  document.querySelectorAll("form[data-pick-confirm]").forEach(function (form) {
    form.addEventListener("submit", function (e) {
      var by = {}, n = 0;
      form.querySelectorAll("[data-pick-row]").forEach(function (r) {
        var c = r.querySelector("td:first-child input[type=checkbox]");
        if (!c || !c.checked || c.disabled) return;
        var g = r.getAttribute("data-group") || "";
        by[g] = (by[g] || 0) + 1;
        n++;
      });
      var extra = form.querySelector("[data-pick-extra]");
      if (n === 0 && !(extra && extra.value.trim())) {
        e.preventDefault();
        window.alert("가져올 사이트를 선택하세요.");
        return;
      }
      var lines = Object.keys(by).map(function (g) { return (g || "선택") + " " + by[g] + "곳"; });
      if (extra && extra.value.trim()) lines.push("신규 사이트 1곳");
      if (!window.confirm(lines.join("\n") + "\n" + form.getAttribute("data-pick-confirm"))) e.preventDefault();
    });
  });
})();
