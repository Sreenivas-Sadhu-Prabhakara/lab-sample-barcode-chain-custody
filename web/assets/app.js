/* Lab sample barcode chain-of-custody — the local interface.
 *
 * Two rules run through this file.
 *
 * Every value that came from a person — a patient's name, an operator's
 * initials, a rejection note — is put on the page with textContent and never
 * with innerHTML. A laboratory types what it types.
 *
 * And a refusal is shown, loudly, exactly as the tool gave it. The API answers
 * a question it cannot answer with a status that is not 2xx and a sentence; the
 * screen shows that sentence and does not carry on as though the scan had
 * worked. There is no path here that turns a refusal into a blank panel.
 */
(function () {
  "use strict";

  var state = null;
  var lastIntake = null;

  // ---------- small helpers ----------

  function $(id) { return document.getElementById(id); }

  function el(tag, className, text) {
    var node = document.createElement(tag);
    if (className) { node.className = className; }
    if (text !== undefined && text !== null) { node.textContent = String(text); }
    return node;
  }

  function clear(node) { while (node.firstChild) { node.removeChild(node.firstChild); } }

  function flash(message, level) {
    var box = $("flash");
    box.textContent = message;
    box.hidden = !message;
    if (level) { box.setAttribute("data-level", level); } else { box.removeAttribute("data-level"); }
  }

  // request returns { ok, status, body }. A refusal is a result, not an
  // exception: the caller has to deal with it.
  function request(method, url, body) {
    var options = { method: method, headers: { "Accept": "application/json" } };
    if (body !== undefined) {
      options.headers["Content-Type"] = "application/json";
      options.body = JSON.stringify(body);
    }
    return fetch(url, options).then(function (response) {
      return response.text().then(function (text) {
        var parsed = null;
        try { parsed = text ? JSON.parse(text) : null; } catch (e) { parsed = null; }
        return { ok: response.ok, status: response.status, body: parsed, text: text };
      });
    });
  }

  // reasonOf never returns an empty string: a blank error box is
  // indistinguishable from the tool having silently accepted something.
  function reasonOf(result) {
    if (result && result.body) {
      if (result.body.error) { return result.body.error; }
      if (result.body.reason) { return result.body.reason; }
    }
    if (result && result.text) { return result.text; }
    return "The tool refused this and gave no reason, which is a bug — please report it.";
  }

  function hours(value) {
    if (value === undefined || value === null) { return ""; }
    return (Math.round(value * 10) / 10).toFixed(1);
  }

  function when(iso) {
    if (!iso) { return ""; }
    var d = new Date(iso);
    if (isNaN(d.getTime())) { return iso; }
    return d.toLocaleString();
  }

  // ---------- tabs ----------

  var tabs = Array.prototype.slice.call(document.querySelectorAll("[data-tab]"));
  tabs.forEach(function (button) {
    button.addEventListener("click", function () {
      tabs.forEach(function (other) {
        var on = other === button;
        other.setAttribute("aria-pressed", on ? "true" : "false");
        $("panel-" + other.getAttribute("data-tab")).hidden = !on;
      });
      if (button.getAttribute("data-tab") === "worklist") { loadBoard(); }
      if (button.getAttribute("data-tab") === "log") { loadLog(); }
      if (button.getAttribute("data-tab") === "scan") { $("scanned").focus(); }
    });
  });

  // ---------- state ----------

  function loadState() {
    return request("GET", "/api/state").then(function (result) {
      if (!result.ok) { flash(reasonOf(result), "bad"); return; }
      state = result.body;
      paintState();
    });
  }

  function paintState() {
    $("data-file").textContent = state.dataFile.split("/").pop();
    $("data-file").title = state.dataFile;
    $("data-file-full").textContent = state.dataFile;

    fillSelect($("station"), state.stations.map(function (s) { return { value: s.code, text: s.label }; }), "receipt");
    fillSelect($("reject-reason"), state.rejectReasons.map(function (r) { return { value: r.code, text: r.label }; }));

    $("s-name").value = state.lab.name || "";
    $("s-prefix").value = state.lab.prefix || "";
    $("s-delay").value = state.lab.maxReceiptDelayHours || 0;
    $("s-operator").value = state.lab.requireOperator ? "yes" : "no";

    paintTubePick();
    paintRoutePick();
    paintTypeList();
    paintReasonList();
    paintChain();
    stationChanged();
  }

  function fillSelect(select, options, preferred) {
    var previous = select.value;
    clear(select);
    options.forEach(function (option) {
      var node = el("option", null, option.text);
      node.value = option.value;
      select.appendChild(node);
    });
    if (previous && options.some(function (o) { return o.value === previous; })) {
      select.value = previous;
    } else if (preferred) {
      select.value = preferred;
    }
  }

  function paintTubePick() {
    var box = $("tube-pick");
    clear(box);
    state.tubeTypes.forEach(function (type) {
      var label = el("label");
      var input = el("input");
      input.type = "number";
      input.min = "0";
      input.max = "9";
      input.step = "1";
      input.value = "0";
      input.setAttribute("data-tube-type", type.code);
      var text = el("span");
      text.appendChild(el("span", "nm", type.label + (type.cap ? " · " + type.cap : "")));
      text.appendChild(el("span", "rt", routeText(type.route)));
      label.appendChild(input);
      label.appendChild(text);
      box.appendChild(label);
    });
  }

  function paintRoutePick() {
    var box = $("route-pick");
    clear(box);
    state.routeStations.forEach(function (station) {
      var label = el("label");
      var input = el("input");
      input.type = "checkbox";
      input.setAttribute("data-route-station", station.code);
      if (station.code === "receipt") { input.checked = true; }
      label.appendChild(input);
      label.appendChild(el("span", "nm", station.label));
      box.appendChild(label);
    });
  }

  function routeText(route) {
    return (route || []).map(function (code) { return labelOfStation(code); }).join(" → ") || "no route";
  }

  function labelOfStation(code) {
    var found = (state && state.stations || []).filter(function (s) { return s.code === code; })[0];
    return found ? found.label : code;
  }

  function paintTypeList() {
    var box = $("type-list");
    clear(box);
    state.tubeTypes.forEach(function (type) {
      var card = el("div", "typecard");
      card.appendChild(el("h4", null, type.label));
      card.appendChild(el("p", null, routeText(type.route) + (type.note ? " — " + type.note : "")));
      var button = el("button", null, "Remove " + type.code);
      button.type = "button";
      button.addEventListener("click", function () { removeType(type.code); });
      card.appendChild(button);
      box.appendChild(card);
    });
  }

  function paintReasonList() {
    var box = $("reason-list");
    clear(box);
    var list = el("div", "route");
    state.rejectReasons.forEach(function (reason) {
      list.appendChild(el("span", "st", reason.label));
    });
    box.appendChild(list);
  }

  function paintChain() {
    var box = $("chain-status");
    clear(box);
    box.className = "chain " + (state.chain.intact ? "ok" : "broken");
    if (!state.chain.intact) {
      box.appendChild(el("div", null, "The custody log does not check out: " + state.chain.problem));
      return;
    }
    if (state.chain.entries === 0) {
      box.appendChild(el("div", null, "No scans recorded yet."));
      return;
    }
    box.appendChild(el("div", null, state.chain.entries + " entries, chain intact."));
    box.appendChild(el("div", null, "Head " + state.chain.head));
    box.appendChild(el("div", null, "Write that head down at the end of a day and the whole log up to that point is pinned: any later change to any earlier entry gives a different head."));
  }

  // ---------- scanning ----------

  function stationChanged() {
    $("reject-fields").hidden = $("station").value !== "reject";
  }

  $("station").addEventListener("change", stationChanged);

  $("scanned").addEventListener("keydown", function (event) {
    if (event.key === "Enter") {
      event.preventDefault();
      doScan();
    }
  });

  $("do-scan").addEventListener("click", doScan);
  $("do-identify").addEventListener("click", doIdentify);

  function scanPayload() {
    return {
      scanned: $("scanned").value,
      station: $("station").value,
      operator: $("operator").value,
      reason: $("station").value === "reject" ? $("reject-reason").value : "",
      note: $("station").value === "reject" ? $("reject-note").value : ""
    };
  }

  function doScan() {
    flash("");
    request("POST", "/api/scan", scanPayload()).then(function (result) {
      var body = result.body || {};
      if (result.ok) {
        showVerdict(true, body);
        $("scanned").value = "";
        $("reject-note").value = "";
      } else {
        showVerdict(false, body, reasonOf(result));
      }
      $("scanned").focus();
      $("scanned").select();
      return loadState();
    });
  }

  function doIdentify() {
    flash("");
    var url = "/api/identify?scanned=" + encodeURIComponent($("scanned").value) +
      "&station=" + encodeURIComponent($("station").value);
    request("GET", url).then(function (result) {
      if (!result.ok) {
        showVerdict(false, {}, reasonOf(result));
        return;
      }
      var body = result.body;
      var box = $("verdict");
      clear(box);
      var panel = el("div", "verdict " + (body.wouldAccept ? "yes" : "no"));
      panel.appendChild(el("div", "k", "Looked up, nothing recorded"));
      panel.appendChild(el("div", "who", body.describe));
      panel.appendChild(el("div", "acc", body.tube.accession + " · " + body.tube.tubeLabel));
      if (body.wouldAccept) {
        panel.appendChild(el("div", "sub", "A scan at " + labelOfStation(body.expect) + " would be accepted."));
      } else if (body.wouldRefuseBy) {
        panel.appendChild(el("div", "reason", "A scan at " + labelOfStation(body.expect) + " would be refused: " + body.wouldRefuseBy.reason));
      }
      box.appendChild(panel);
      paintTubeState(body.state, body.tube);
    });
  }

  function showVerdict(accepted, body, reason) {
    var box = $("verdict");
    clear(box);
    var panel = el("div", "verdict " + (accepted ? "yes" : "no"));
    panel.appendChild(el("div", "k", labelOfStation($("station").value)));
    panel.appendChild(el("div", "v", accepted ? "Recorded" : "Refused"));

    if (body.describe) {
      panel.appendChild(el("div", "who", body.describe));
    }
    if (body.tube && body.tube.accession) {
      panel.appendChild(el("div", "acc", body.tube.accession + " · " + body.tube.tubeLabel +
        (body.tube.tests && body.tube.tests.length ? " · " + body.tube.tests.join(", ") : "")));
    }
    if (!accepted) {
      panel.appendChild(el("div", "reason", reason));
      if (body.event && body.event.seq) {
        panel.appendChild(el("div", "sub", "Written to the custody log as entry " + body.event.seq + " — a refusal is evidence."));
      } else {
        panel.appendChild(el("div", "sub", "Nothing was written to the custody log: the tool does not know enough about this scan to record a meaningful entry."));
      }
    } else if (body.state) {
      if (body.state.rejected) {
        panel.appendChild(el("div", "sub", "This sample is now out of play. A fresh sample needs a fresh accession number and a fresh label."));
      } else if (body.state.complete) {
        panel.appendChild(el("div", "sub", "Route finished — custody has passed to reporting."));
      } else {
        panel.appendChild(el("div", "sub", "Next: " + body.state.nextLabel));
      }
      if (body.receiptDelayHours) {
        var delay = "Reached the laboratory " + hours(body.receiptDelayHours) + " hours after collection.";
        if (body.delayExceeded) { delay += " That is past this laboratory's own limit."; }
        panel.appendChild(el("div", "sub", delay));
      }
    }
    box.appendChild(panel);
    paintTubeState(body.state, body.tube);
  }

  function paintTubeState(tubeState, tube) {
    var box = $("scan-state");
    clear(box);
    if (!tubeState || !tube) { return; }

    var route = el("div", "route");
    var done = {};
    (tubeState.done || []).forEach(function (step) { done[step.station] = step; });
    (tubeState.route || []).forEach(function (station) {
      var cls = "st";
      if (done[station]) { cls += " done"; }
      else if (station === tubeState.next) { cls += " next"; }
      route.appendChild(el("span", cls, labelOfStation(station)));
    });
    box.appendChild(route);

    var list = el("ul", "timeline");
    (tubeState.done || []).forEach(function (step) {
      var item = el("li");
      item.appendChild(el("span", "when", when(step.at)));
      var what = el("span", "what");
      what.appendChild(el("strong", null, step.label));
      what.appendChild(document.createTextNode(step.operator ? " — " + step.operator : ""));
      item.appendChild(what);
      list.appendChild(item);
    });
    if (tubeState.rejected) {
      var rejected = el("li", "refused");
      rejected.appendChild(el("span", "when", when(tubeState.rejectedAt)));
      var why = el("span", "what");
      why.appendChild(el("strong", null, "Rejected — " + tubeState.rejectReason));
      if (tubeState.rejectNote) { why.appendChild(el("span", "meta", tubeState.rejectNote)); }
      rejected.appendChild(why);
      list.appendChild(rejected);
    }
    if (list.childNodes.length) { box.appendChild(list); }

    if (tubeState.refusals) {
      box.appendChild(el("p", "hint", tubeState.refusals + " refused scan(s) against this tube." +
        (tubeState.lastRefusal ? " Most recent: " + tubeState.lastRefusal.reason : "")));
    }
  }

  // ---------- intake ----------

  $("do-intake").addEventListener("click", function () {
    flash("");
    var tubes = [];
    var tests = $("p-tests").value.split(",").map(function (t) { return t.trim(); })
      .filter(function (t) { return t.length > 0; });
    Array.prototype.slice.call(document.querySelectorAll("[data-tube-type]")).forEach(function (input) {
      var count = parseInt(input.value, 10) || 0;
      for (var i = 0; i < count; i++) {
        tubes.push({ tubeType: input.getAttribute("data-tube-type"), tests: tests });
      }
    });

    var payload = {
      name: $("p-name").value,
      sex: $("p-sex").value,
      ageYears: parseInt($("p-age").value, 10) || 0,
      phone: $("p-phone").value,
      referrer: $("p-referrer").value,
      note: "",
      collectedBy: $("operator").value,
      tubes: tubes
    };
    var collected = $("p-collected").value;
    if (collected) { payload.collectedAt = new Date(collected).toISOString(); }

    request("POST", "/api/intake", payload).then(function (result) {
      if (!result.ok) {
        flash(reasonOf(result), "bad");
        clear($("intake-result"));
        $("do-print").hidden = true;
        return;
      }
      lastIntake = result.body;
      flash("Registered " + lastIntake.patient.name + " as " + lastIntake.patient.id +
        " with " + lastIntake.tubes.length + " tube(s). Print the labels before the tubes leave the counter.", "ok");
      paintIntake();
      $("p-name").value = "";
      $("p-age").value = "";
      $("p-sex").value = "";
      $("p-phone").value = "";
      return loadState();
    });
  });

  $("do-print").addEventListener("click", function () { window.print(); });

  function paintIntake() {
    var box = $("intake-result");
    clear(box);
    if (!lastIntake) { return; }
    box.appendChild(el("h3", "sub", "Labels for " + lastIntake.patient.describe));

    var labels = el("div", "labels");
    lastIntake.labels.forEach(function (label) {
      var card = el("div", "labelcard");
      var img = document.createElement("img");
      img.src = label.url;
      img.alt = "Specimen label " + label.accession;
      card.appendChild(img);
      card.appendChild(el("div", "cap", label.accession));
      labels.appendChild(card);
    });
    box.appendChild(labels);
    $("do-print").hidden = false;
  }

  // ---------- worklist ----------

  function loadBoard() {
    request("GET", "/api/board").then(function (result) {
      if (!result.ok) { flash(reasonOf(result), "bad"); return; }
      paintBoard(result.body);
    });
  }

  var statusChip = {
    unlinked: ["red", "patient record missing"],
    rejected: ["red", "rejected"],
    attention: ["amber", "needs a look"],
    waiting: ["blue", "in progress"],
    complete: ["green", "with reporting"]
  };

  function paintBoard(board) {
    var body = $("board-table").querySelector("tbody");
    clear(body);
    $("board-empty").hidden = board.rows.length > 0;
    $("board-table").hidden = board.rows.length === 0;

    board.rows.forEach(function (row) {
      var tr = el("tr");
      if (row.status === "rejected" || row.status === "unlinked") { tr.className = "gone"; }

      var chipInfo = statusChip[row.status] || ["", row.status];
      var statusCell = el("td");
      statusCell.appendChild(el("span", "chip " + chipInfo[0], chipInfo[1]));
      tr.appendChild(statusCell);

      tr.appendChild(el("td", "mono", row.tube.accession));

      var who = el("td");
      who.appendChild(document.createTextNode(row.patient || "—"));
      who.appendChild(el("span", "sub2", row.describe));
      tr.appendChild(who);

      tr.appendChild(el("td", null, row.tube.tubeLabel));

      var routeCell = el("td");
      var route = el("div", "route");
      var done = {};
      (row.state.done || []).forEach(function (step) { done[step.station] = true; });
      (row.tube.route || []).forEach(function (station) {
        var cls = "st";
        if (done[station]) { cls += " done"; }
        else if (station === row.state.next) { cls += " next"; }
        route.appendChild(el("span", cls, labelOfStation(station)));
      });
      routeCell.appendChild(route);
      tr.appendChild(routeCell);

      tr.appendChild(el("td", null, row.state.rejected ? "nothing — rejected"
        : (row.state.complete ? "nothing — finished" : row.state.nextLabel)));
      tr.appendChild(el("td", "num", hours(row.waitingHours)));

      var acts = el("td", "acts");
      var open = el("button", null, "Log");
      open.type = "button";
      open.addEventListener("click", function () {
        $("log-accession").value = row.tube.accession;
        tabs.filter(function (b) { return b.getAttribute("data-tab") === "log"; })[0].click();
        loadLog();
      });
      acts.appendChild(open);
      tr.appendChild(acts);

      body.appendChild(tr);
    });

    var counts = $("board-counts");
    clear(counts);
    [
      ["grey", "Tubes", board.counts.tubes],
      ["red", "Unlinked", board.counts.unlinked],
      ["red", "Rejected", board.counts.rejected],
      ["amber", "Needs a look", board.counts.attention],
      ["grey", "In progress", board.counts.waiting],
      ["green", "With reporting", board.counts.complete]
    ].forEach(function (entry) {
      var card = el("div", "c " + entry[0]);
      card.appendChild(el("div", "n", entry[2]));
      card.appendChild(el("div", "l", entry[1]));
      counts.appendChild(card);
    });
  }

  // ---------- custody log ----------

  $("do-log").addEventListener("click", loadLog);

  function loadLog() {
    flash("");
    var accession = $("log-accession").value.trim();
    var url = "/api/log?limit=" + encodeURIComponent($("log-limit").value || "100");
    if (accession) { url += "&accession=" + encodeURIComponent(accession); }
    request("GET", url).then(function (result) {
      if (!result.ok) {
        flash(reasonOf(result), "bad");
        clear($("log-list"));
        $("log-empty").hidden = false;
        return;
      }
      paintLog(result.body);
    });
  }

  function paintLog(log) {
    var list = $("log-list");
    clear(list);
    $("log-empty").hidden = log.events.length > 0;
    log.events.forEach(function (event) {
      var item = el("li", event.accepted ? "" : "refused");
      item.appendChild(el("span", "when", when(event.at)));
      var what = el("span", "what");
      what.appendChild(el("strong", null, "#" + event.seq + " " + labelOfStation(event.station) +
        (event.accepted ? "" : " — refused")));
      var line = " · " + (event.accession || "not identified");
      if (event.operator) { line += " · " + event.operator; }
      if (event.reason) { line += " · " + event.reason; }
      what.appendChild(document.createTextNode(line));
      if (event.refusal) { what.appendChild(el("span", "why", event.refusal.reason)); }
      if (event.note) { what.appendChild(el("span", "meta", event.note)); }
      what.appendChild(el("span", "meta", "scanned " + JSON.stringify(event.scanned) + " · " + event.hash.slice(0, 16)));
      item.appendChild(what);
      list.appendChild(item);
    });
    if (log.chain && state) {
      state.chain = log.chain;
      paintChain();
    }
  }

  // ---------- settings ----------

  $("do-settings").addEventListener("click", function () {
    flash("");
    request("PUT", "/api/settings", {
      name: $("s-name").value,
      prefix: $("s-prefix").value,
      requireOperator: $("s-operator").value === "yes",
      maxReceiptDelayHours: parseInt($("s-delay").value, 10) || 0
    }).then(function (result) {
      if (!result.ok) { flash(reasonOf(result), "bad"); return; }
      state = result.body;
      paintState();
      flash("Settings saved. The laboratory code applies to accession numbers issued from now on.", "ok");
    });
  });

  $("do-type").addEventListener("click", function () {
    flash("");
    var route = [];
    state.routeStations.forEach(function (station) {
      var input = document.querySelector('[data-route-station="' + station.code + '"]');
      if (input && input.checked) { route.push(station.code); }
    });
    request("PUT", "/api/tube-type", {
      code: $("t-code").value,
      label: $("t-label").value,
      cap: $("t-cap").value,
      route: route,
      note: $("t-note").value
    }).then(function (result) {
      if (!result.ok) { flash(reasonOf(result), "bad"); return; }
      state = result.body;
      paintState();
      flash("Tube type saved. Tubes already registered keep the route they were registered with.", "ok");
    });
  });

  function removeType(code) {
    flash("");
    request("DELETE", "/api/tube-type?code=" + encodeURIComponent(code)).then(function (result) {
      if (!result.ok) { flash(reasonOf(result), "bad"); return; }
      state = result.body;
      paintState();
      flash("Removed " + code + " from the list of tube types.", "ok");
    });
  }

  // ---------- start ----------

  loadState().then(function () {
    if (state && !state.chain.intact) {
      flash("The custody log in this data file does not check out. Nothing has been changed — take the file to whoever maintains it before any of these samples is reported.", "bad");
    }
    $("scanned").focus();
  });
})();
