// 95-285: 방문 날짜가 이 계획과 다른 연도면 안내하고, 그 연도 계획이 없으면 만들지 먼저 묻는다.
(function (root) {
  function config() {
    var el = document.getElementById("mnt-plan-years");
    if (!el) return null;
    return {
      year: Number(el.getAttribute("data-plan-year")) || 0,
      years: String(el.getAttribute("data-years") || "").split(",").filter(Boolean).map(Number),
      canCreate: el.getAttribute("data-can-create") === "1"
    };
  }

  function yearOf(date) {
    var m = /^(\d{4})-\d{2}-\d{2}$/.exec(String(date || ""));
    return m ? Number(m[1]) : 0;
  }

  function note(cfg, date) {
    var y = yearOf(date);
    if (!cfg || !y || y === cfg.year) return "";
    if (cfg.years.indexOf(y) >= 0) return y + "년 계획에 등록됩니다.";
    if (cfg.canCreate) return y + "년 계획이 아직 없습니다. 저장할 때 만들지 묻습니다.";
    return y + "년 계획이 아직 없습니다. 관리자에게 계획 생성을 요청하세요.";
  }

  function setCreate(form, on) {
    var inp = form.querySelector('input[name="create_plan"]');
    if (!on) {
      if (inp) inp.remove();
      return;
    }
    if (!inp) {
      inp = document.createElement("input");
      inp.type = "hidden";
      inp.name = "create_plan";
      form.appendChild(inp);
    }
    inp.value = "1";
  }

  function visitForm(t) {
    return t && t.closest ? t.closest("form[data-mnt-visit-form]") : null;
  }

  function refresh(form) {
    var date = form.querySelector('[name="visit_date"]');
    var box = form.querySelector("[data-mnt-year-note]");
    if (!date || !box) return;
    var msg = note(config(), date.value);
    box.textContent = msg;
    box.hidden = !msg;
  }

  function onSubmit(e) {
    var form = visitForm(e.target);
    if (!form) return;
    var cfg = config();
    var date = form.querySelector('[name="visit_date"]');
    var y = date ? yearOf(date.value) : 0;
    setCreate(form, false);
    if (!cfg || !y || y === cfg.year || cfg.years.indexOf(y) >= 0 || !cfg.canCreate) return;
    if (root.confirm(y + "년 계획이 없습니다. " + y + "년 계획을 만들고 저장할까요?")) {
      setCreate(form, true);
      return;
    }
    e.preventDefault();
    e.stopImmediatePropagation();
  }

  if (typeof document !== "undefined" && !root.__mntPlanYearBound) {
    root.__mntPlanYearBound = true;
    document.addEventListener("submit", onSubmit, true);
    document.addEventListener("input", function (e) {
      var form = visitForm(e.target);
      if (form) refresh(form);
    });
    document.addEventListener("focusin", function (e) {
      var form = visitForm(e.target);
      if (form) refresh(form);
    });
  }

  var api = { note: note, yearOf: yearOf };
  if (typeof module !== "undefined" && module.exports) module.exports = api;
  root.MntPlanYear = api;
})(typeof window !== "undefined" ? window : globalThis);
