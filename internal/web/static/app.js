// Progressive enhancement only. Every action on this panel is an ordinary form
// post and works with this file blocked; what follows adds confirmations, a
// live file name preview, and pickers for database and collection names.

(function () {
  "use strict";

  document.documentElement.classList.add("js");

  // --- the sidebar folds into a menu on narrow screens ----------------------
  //
  // Without this script the links simply stay visible.

  var sidebar = document.querySelector(".sidebar");
  var navToggle = document.querySelector(".nav-toggle");
  if (sidebar && navToggle) {
    navToggle.hidden = false;
    navToggle.addEventListener("click", function () {
      var open = sidebar.classList.toggle("open");
      navToggle.setAttribute("aria-expanded", open ? "true" : "false");
    });
    var closeNav = function (returnFocus) {
      if (!sidebar.classList.contains("open")) return;
      sidebar.classList.remove("open");
      navToggle.setAttribute("aria-expanded", "false");
      if (returnFocus) navToggle.focus();
    };
    document.addEventListener("keydown", function (event) {
      if (event.key === "Escape") closeNav(true);
    });
    // A tap outside the menu, or tabbing out of it, closes it.
    document.addEventListener("click", function (event) {
      if (!sidebar.contains(event.target)) closeNav(false);
    });
    sidebar.addEventListener("focusout", function (event) {
      if (event.relatedTarget && !sidebar.contains(event.relatedTarget)) closeNav(false);
    });
  }

  // --- theme switch ---------------------------------------------------------
  //
  // Without this script each button posts to /theme and the page reloads in
  // the new theme. With it, the cookie is written here and the page switches
  // in place. The server reads the same cookie to set data-theme on <html>.

  var themeSwitch = document.querySelector(".theme-switch");
  if (themeSwitch) {
    themeSwitch.addEventListener("click", function (event) {
      var button = event.target.closest && event.target.closest("button[name=theme]");
      if (!button) return;
      event.preventDefault();
      var theme = button.value;
      var secure = location.protocol === "https:" ? "; Secure" : "";
      if (theme === "light" || theme === "dark") {
        document.documentElement.setAttribute("data-theme", theme);
        document.cookie = "feather_theme=" + theme + "; Path=/; Max-Age=34560000; SameSite=Lax" + secure;
      } else {
        document.documentElement.removeAttribute("data-theme");
        document.cookie = "feather_theme=; Path=/; Max-Age=0; SameSite=Lax" + secure;
      }
      themeSwitch.querySelectorAll("button[name=theme]").forEach(function (other) {
        other.setAttribute("aria-pressed", other === button ? "true" : "false");
      });
    });
  }

  // --- section navigation on long pages -------------------------------------
  //
  // Plain in-page links without this script; with it, the section being read
  // is marked: the last one whose top has passed the top of the window.

  var sectionLinks = [].slice.call(document.querySelectorAll(".section-nav a"));
  if (sectionLinks.length) {
    var sections = sectionLinks.map(function (link) {
      return document.getElementById(link.getAttribute("href").slice(1));
    });
    var markSection = function () {
      var current = 0;
      sections.forEach(function (section, i) {
        if (section && section.getBoundingClientRect().top <= 100) current = i;
      });
      // The last sections may be too short to ever reach the top.
      if (window.innerHeight + window.scrollY >= document.documentElement.scrollHeight - 2) {
        current = sections.length - 1;
      }
      sectionLinks.forEach(function (link, i) {
        if (i === current) link.setAttribute("aria-current", "true");
        else link.removeAttribute("aria-current");
      });
    };
    window.addEventListener("scroll", markSection, { passive: true });
    window.addEventListener("resize", markSection);
    markSection();
  }

  // --- row overflow menus (<details class="row-menu">) ----------------------
  //
  // Without this script a menu still opens and closes on its own summary.
  // With it, only one is open at a time, and a click outside or Escape
  // closes it.

  var menus = document.querySelectorAll("details.row-menu");
  if (menus.length) {
    // Tables scroll inside their card, which would clip the menu; it is
    // pinned to the viewport under its button instead, and follows it.
    var place = function (menu) {
      var list = menu.querySelector(".menu");
      var summary = menu.querySelector("summary");
      if (!list || !summary) return;
      var box = summary.getBoundingClientRect();
      list.classList.add("floating");
      list.style.top = Math.round(box.bottom + 4) + "px";
      list.style.right = Math.round(document.documentElement.clientWidth - box.right) + "px";
    };
    var closeMenus = function (except) {
      menus.forEach(function (menu) {
        if (menu !== except) menu.open = false;
      });
    };
    menus.forEach(function (menu) {
      menu.addEventListener("toggle", function () {
        if (!menu.open) return;
        closeMenus(menu);
        place(menu);
      });
    });
    document.addEventListener("click", function (event) {
      var inside = event.target.closest && event.target.closest("details.row-menu");
      closeMenus(inside);
    });
    var placeOpen = function () {
      document.querySelectorAll("details.row-menu[open]").forEach(place);
    };
    window.addEventListener("scroll", placeOpen, true);
    window.addEventListener("resize", placeOpen);
    document.addEventListener("keydown", function (event) {
      if (event.key !== "Escape") return;
      var open = document.querySelector("details.row-menu[open]");
      if (open) {
        open.open = false;
        var summary = open.querySelector("summary");
        if (summary) summary.focus();
      }
    });
  }

  // --- selects that submit their form on change -----------------------------
  //
  // An inline onchange handler is blocked by the CSP; this is its replacement.
  // The form keeps a submit button for when this file does not load.

  document.querySelectorAll("[data-autosubmit]").forEach(function (select) {
    select.addEventListener("change", function () {
      if (select.form) select.form.submit();
    });
  });

  // --- a date range picker ---------------------------------------------------
  //
  // Two date inputs become one button and a calendar. The inputs stay in the
  // form, hidden, and carry the values. Dates are handled as YYYY-MM-DD, which
  // sorts as text, and "today" is the server's, whose days the filter uses.

  var dateRange = function (root) {
    var from = root.querySelector("[name=from]");
    var to = root.querySelector("[name=to]");
    var today = root.getAttribute("data-today");
    var MONTHS = ["January", "February", "March", "April", "May", "June", "July",
      "August", "September", "October", "November", "December"];

    var parse = function (iso) { return new Date(iso + "T00:00:00Z"); };
    var format = function (date) { return date.toISOString().slice(0, 10); };
    var addDays = function (iso, days) {
      var date = parse(iso);
      date.setUTCDate(date.getUTCDate() + days);
      return format(date);
    };
    // The same day of another month, or that month's last day.
    var addMonths = function (iso, months) {
      var date = parse(iso);
      var day = date.getUTCDate();
      date.setUTCDate(1);
      date.setUTCMonth(date.getUTCMonth() + months + 1, 0);
      date.setUTCDate(Math.min(day, date.getUTCDate()));
      return format(date);
    };
    var notAfterToday = function (iso) { return iso > today ? today : iso; };
    var label = function (iso) {
      var date = parse(iso);
      return date.getUTCDate() + " " + MONTHS[date.getUTCMonth()].slice(0, 3) + " " + date.getUTCFullYear();
    };
    var make = function (tag, className, text) {
      var el = document.createElement(tag);
      if (tag === "button") el.type = "button";
      if (className) el.className = className;
      if (text) el.textContent = text;
      return el;
    };

    var presets = [
      { name: "Any time", from: "", to: "" },
      { name: "Today", from: today, to: today },
      { name: "Yesterday", from: addDays(today, -1), to: addDays(today, -1) },
      { name: "Last 7 days", from: addDays(today, -6), to: today },
      { name: "Last 30 days", from: addDays(today, -29), to: today },
      { name: "This month", from: today.slice(0, 8) + "01", to: today }
    ];
    var describe = function (start, end) {
      if (!start && !end) return "Any time";
      if (!end) return "Since " + label(start);
      if (!start) return "Until " + label(end);
      return start === end ? label(start) : label(start) + " – " + label(end);
    };

    var start, end; // the range shown in the calendar
    var picking = false; // a first day is chosen, the last is not
    var cursor; // the day the arrow keys are on; its month is the one shown

    var button = make("button", "date-button");
    button.setAttribute("aria-haspopup", "dialog");
    button.setAttribute("aria-expanded", "false");
    button.appendChild(make("span", "date-label", "Dates"));
    button.appendChild(make("span", "", describe(from.defaultValue, to.defaultValue)));

    var popup = make("div", "date-popup");
    popup.hidden = true;
    popup.setAttribute("role", "dialog");
    popup.setAttribute("aria-label", "Choose dates");

    var apply = function (first, last) {
      from.value = first;
      to.value = last;
      root.closest("form").submit();
    };

    var presetList = make("div", "date-presets");
    presets.forEach(function (preset) {
      var item = make("button", "", preset.name);
      item.setAttribute("aria-pressed",
        preset.from === from.defaultValue && preset.to === to.defaultValue ? "true" : "false");
      item.addEventListener("click", function () { apply(preset.from, preset.to); });
      presetList.appendChild(item);
    });

    var calendar = make("div", "date-calendar");
    var head = make("div", "date-head");
    var previous = make("button", "date-step prev");
    previous.setAttribute("aria-label", "Previous month");
    var next = make("button", "date-step next");
    next.setAttribute("aria-label", "Next month");
    var month = make("div", "date-month");
    month.setAttribute("aria-live", "polite");
    head.append(previous, month, next);

    var table = make("table", "date-days");
    var weekdays = make("tr");
    ["Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"].forEach(function (name) {
      var cell = make("th", "", name.slice(0, 2));
      cell.scope = "col";
      cell.abbr = name;
      weekdays.appendChild(cell);
    });
    var thead = make("thead");
    thead.appendChild(weekdays);
    var days = make("tbody");
    table.append(thead, days);

    var foot = make("div", "date-foot");
    var hint = make("span");
    hint.setAttribute("aria-live", "polite");
    var since = make("button", "btn small", "No end date");
    since.addEventListener("click", function () { apply(start, ""); });
    foot.append(hint, since);
    calendar.append(head, table, foot);
    popup.append(presetList, calendar);

    // Marks the range, up to the day under the pointer while one is picked.
    var paint = function (hover) {
      var first = start;
      var last = picking ? hover || start : end;
      if (first && last && last < first) { var swap = first; first = last; last = swap; }
      days.querySelectorAll("button").forEach(function (day) {
        var iso = day.value;
        var cell = day.parentNode;
        cell.classList.toggle("in-range", Boolean((first || last) && (!first || iso >= first) && (!last || iso <= last)));
        cell.classList.toggle("range-start", iso === first);
        cell.classList.toggle("range-end", iso === last);
        day.setAttribute("aria-pressed", iso === first || iso === last ? "true" : "false");
      });
    };

    var draw = function (focus) {
      var firstDay = cursor.slice(0, 8) + "01";
      var date = parse(firstDay);
      month.textContent = MONTHS[date.getUTCMonth()] + " " + date.getUTCFullYear();
      next.disabled = cursor.slice(0, 7) >= today.slice(0, 7);
      hint.textContent = picking ? "Now pick the last day" : "Pick the first day";
      since.hidden = !picking;

      days.textContent = "";
      // Always six weeks, so the popup keeps its height from month to month.
      var iso = addDays(firstDay, -((date.getUTCDay() + 6) % 7));
      for (var week = 0; week < 6; week++) {
        var row = make("tr");
        for (var i = 0; i < 7; i++, iso = addDays(iso, 1)) {
          var cell = make("td", iso === today ? "today" : "");
          if (iso.slice(0, 7) === cursor.slice(0, 7)) {
            var day = make("button", "", String(Number(iso.slice(8))));
            day.value = iso;
            day.disabled = iso > today;
            day.tabIndex = iso === cursor ? 0 : -1;
            day.setAttribute("aria-label", label(iso));
            if (iso === today) day.setAttribute("aria-current", "date");
            cell.appendChild(day);
          } else {
            cell.appendChild(make("div", "date-blank"));
          }
          row.appendChild(cell);
        }
        days.appendChild(row);
      }
      paint();
      if (focus) days.querySelector("[tabindex='0']").focus();
    };

    var close = function (returnFocus) {
      if (popup.hidden) return;
      popup.hidden = true;
      button.setAttribute("aria-expanded", "false");
      if (returnFocus) button.focus();
    };
    var open = function () {
      start = from.defaultValue;
      end = to.defaultValue;
      picking = false;
      cursor = notAfterToday(end || start || today);
      popup.hidden = false;
      button.setAttribute("aria-expanded", "true");
      popup.classList.remove("end");
      popup.classList.toggle("end", popup.getBoundingClientRect().right > document.documentElement.clientWidth);
      draw(true);
    };

    button.addEventListener("click", function () {
      if (popup.hidden) open(); else close(true);
    });
    previous.addEventListener("click", function () { cursor = addMonths(cursor, -1); draw(); });
    next.addEventListener("click", function () { cursor = notAfterToday(addMonths(cursor, 1)); draw(); });

    days.addEventListener("click", function (event) {
      var day = event.target.closest("button");
      if (!day) return;
      if (picking) {
        // Picked backwards, the two days still name one range.
        if (day.value < start) apply(day.value, start); else apply(start, day.value);
        return;
      }
      start = cursor = day.value;
      end = "";
      picking = true;
      draw(true);
    });
    days.addEventListener("mouseover", function (event) {
      var day = event.target.closest("button");
      if (picking && day && !day.disabled) paint(day.value);
    });
    days.addEventListener("mouseleave", function () { if (picking) paint(); });
    days.addEventListener("keydown", function (event) {
      var move = {
        ArrowLeft: function () { return addDays(cursor, -1); },
        ArrowRight: function () { return addDays(cursor, 1); },
        ArrowUp: function () { return addDays(cursor, -7); },
        ArrowDown: function () { return addDays(cursor, 7); },
        PageUp: function () { return addMonths(cursor, -1); },
        PageDown: function () { return addMonths(cursor, 1); }
      }[event.key];
      if (!move || event.altKey || event.ctrlKey || event.metaKey) return;
      event.preventDefault();
      cursor = event.target.value || cursor;
      cursor = notAfterToday(move());
      draw(true);
      if (picking) paint(cursor);
    });

    root.addEventListener("keydown", function (event) {
      if (event.key === "Escape") close(true);
    });
    // On press, not click: a click on a day redraws the calendar, and the day
    // is then no longer inside it.
    document.addEventListener("pointerdown", function (event) {
      if (!root.contains(event.target)) close(false);
    });
    root.addEventListener("focusout", function (event) {
      if (event.relatedTarget && !root.contains(event.relatedTarget)) close(false);
    });
    // Coming back to this page, the browser may restore dates it is not showing.
    window.addEventListener("pageshow", function () {
      from.value = from.defaultValue;
      to.value = to.defaultValue;
      close(false);
    });

    Array.prototype.forEach.call(root.children, function (el) { el.hidden = true; });
    root.append(button, popup);
  };
  document.querySelectorAll("[data-date-range]").forEach(dateRange);

  // --- confirmations for anything destructive ------------------------------

  document.addEventListener("submit", function (event) {
    // On the form, or on the button that submitted it when only one of a
    // form's buttons is destructive.
    var message = event.target.getAttribute("data-confirm") ||
      (event.submitter && event.submitter.getAttribute("data-confirm"));
    if (message && !window.confirm(message)) {
      event.preventDefault();
    }
  });

  // --- forms that open in a popup ------------------------------------------
  //
  // Without this script the dialogs render inline as ordinary forms and the
  // buttons that open them stay hidden.

  if (typeof HTMLDialogElement === "function") {
    document.querySelectorAll("[data-dialog-buttons], [data-dialog-close]").forEach(function (el) {
      el.hidden = false;
    });
    document.querySelectorAll("[data-dialog-open]").forEach(function (button) {
      var dialog = document.getElementById(button.getAttribute("data-dialog-open"));
      if (!dialog) return;
      button.addEventListener("click", function () {
        dialog.showModal();
      });
    });
    document.querySelectorAll("dialog.modal").forEach(function (dialog) {
      // A click on the backdrop lands on the dialog itself, outside its box.
      dialog.addEventListener("click", function (event) {
        if (event.target === dialog) dialog.close();
      });
      dialog.querySelectorAll("[data-dialog-close]").forEach(function (button) {
        button.addEventListener("click", function () {
          dialog.close();
        });
      });
    });
    // A download leaves the page where it is, so the popup would stay open over
    // it. Closed after the form data has been gathered; the passphrases go too.
    document.querySelectorAll("form[data-dialog-download]").forEach(function (form) {
      form.addEventListener("submit", function () {
        window.setTimeout(function () {
          var dialog = form.closest("dialog");
          if (dialog) dialog.close();
          form.querySelectorAll('input[type="password"]').forEach(function (input) {
            input.value = "";
          });
        }, 0);
      });
    });
  }

  // --- file name template preview ------------------------------------------

  var template = document.querySelector("[data-key-template]");
  var preview = document.querySelector("[data-key-preview]");

  if (template && preview) {
    var pad = function (n, width) {
      var s = String(n);
      while (s.length < width) s = "0" + s;
      return s;
    };

    var render = function () {
      var now = new Date();
      var codec = document.getElementById("codec");
      var ext = codec && codec.value === "zstd" ? ".ndjson.zst" : ".ndjson.gz";
      var values = {
        "{config}": value("name") || "config",
        "{db}": value("database") || "database",
        "{collection}": value("collection") || "collection",
        "{runId}": "0f5b1c9a-3d4e-4a1b-9c8d-7e6f5a4b3c2d",
        "{seq}": "00001",
        "{yyyy}": String(now.getUTCFullYear()),
        "{MM}": pad(now.getUTCMonth() + 1, 2),
        "{dd}": pad(now.getUTCDate(), 2),
        "{HH}": pad(now.getUTCHours(), 2),
        "{mm}": pad(now.getUTCMinutes(), 2),
        "{ts}":
          String(now.getUTCFullYear()) + pad(now.getUTCMonth() + 1, 2) + pad(now.getUTCDate(), 2) +
          "T" + pad(now.getUTCHours(), 2) + pad(now.getUTCMinutes(), 2) + pad(now.getUTCSeconds(), 2) + "Z",
        "{ext}": ext
      };

      var out = template.value;
      Object.keys(values).forEach(function (token) {
        out = out.split(token).join(values[token]);
      });
      preview.textContent = out.replace(/^\//, "") || "—";
    };

    var value = function (id) {
      var el = document.getElementById(id);
      return el ? el.value.trim() : "";
    };

    ["keyTemplate", "name", "database", "collection", "codec"].forEach(function (id) {
      var el = document.getElementById(id);
      if (el) {
        el.addEventListener("input", render);
        el.addEventListener("change", render);
      }
    });
    render();
  }

  // --- schedule kind switch -------------------------------------------------

  var kind = document.querySelector("[data-schedule-kind]");
  if (kind) {
    var applyKind = function () {
      document.querySelectorAll("[data-schedule]").forEach(function (field) {
        field.hidden = field.getAttribute("data-schedule") !== kind.value;
      });
    };
    kind.addEventListener("change", applyKind);
    applyKind();
  }

  // --- deletion switch ------------------------------------------------------

  var deletion = document.querySelector("[data-deletion]");
  var deletionDetails = document.querySelector("[data-deletion-details]");
  if (deletion && deletionDetails) {
    deletion.addEventListener("change", function () {
      deletionDetails.hidden = !deletion.checked;
    });

    // Turning deletion on in the form asks first, as the list's switch does.
    var deletionWasOn = deletion.checked;
    if (deletion.form) {
      deletion.form.addEventListener("submit", function (event) {
        if (deletion.checked && !deletionWasOn && !window.confirm(
          "Turn on deletion for this config? Documents matching its filter will be removed from MongoDB " +
          "after every copy is stored and verified. Feather recommends saving it paused, then Count matches " +
          "and Dry run, before enabling the schedule.")) {
          event.preventDefault();
        }
      });

      // Count matches, Dry run and Run now act on the saved config: once the
      // form has unsaved edits they wait for Save.
      var savedActions = document.querySelectorAll("[data-saved-action]");
      var markDirty = function () {
        savedActions.forEach(function (button) {
          button.disabled = true;
          button.title = "Save changes first";
        });
      };
      deletion.form.addEventListener("input", markDirty);
      deletion.form.addEventListener("change", markDirty);
    }
  }

  // --- the provider decides which half of the form applies ------------------
  //
  // Both halves are in the page so the form still works with this script
  // disabled; the server reads only the fields its provider uses.

  var provider = document.querySelector("[data-provider]");
  var pathStyle = document.querySelector("[data-path-style]");
  if (provider) {
    var providerFields = document.querySelectorAll("[data-provider-fields]");

    var showProviderFields = function () {
      var family = provider.value === "gdrive" ? "gdrive" : "s3";
      providerFields.forEach(function (block) {
        block.hidden = block.getAttribute("data-provider-fields") !== family;
      });
    };

    provider.addEventListener("change", function () {
      // Oracle only speaks path-style addressing.
      if (pathStyle && provider.value === "oci") {
        pathStyle.checked = true;
      }
      showProviderFields();
    });
    showProviderFields();
  }

  // --- ticking archives to import --------------------------------------------
  //
  // Without this script the boxes still submit with the form; there is just no
  // count and no "select all".

  var bulk = document.querySelector("[data-bulk]");
  if (bulk) {
    var bulkItems = Array.prototype.slice.call(document.querySelectorAll("[data-bulk-item]"));
    var bulkAll = bulk.querySelector("[data-bulk-all]");
    var bulkCount = bulk.querySelector("[data-bulk-count]");
    var bulkHint = bulkCount.textContent;
    var applyBulk = function () {
      var picked = bulkItems.filter(function (box) { return box.checked; }).length;
      bulkAll.checked = picked === bulkItems.length;
      bulkAll.indeterminate = picked > 0 && picked < bulkItems.length;
      bulkCount.textContent = picked ? picked + " selected" : bulkHint;
      bulk.querySelector("[data-bulk-submit]").disabled = picked === 0;
    };
    bulk.querySelector("[data-bulk-all-label]").hidden = false;
    bulkAll.addEventListener("change", function () {
      bulkItems.forEach(function (box) { box.checked = bulkAll.checked; });
      applyBulk();
    });
    bulkItems.forEach(function (box) { box.addEventListener("change", applyBulk); });
    // Going back to this page can bring the ticks back with it.
    window.addEventListener("pageshow", applyBulk);
    applyBulk();
  }

  // --- import mode: the password is only for replacing -----------------------
  //
  // Without this script the password field is always shown, and the server
  // only reads it for a replace.

  var importModes = document.querySelectorAll("[data-import-mode]");
  if (importModes.length) {
    var applyImportMode = function () {
      var replace = false;
      importModes.forEach(function (radio) {
        if (radio.checked && radio.value === "replace") replace = true;
      });
      document.querySelectorAll("[data-replace-only]").forEach(function (el) {
        el.hidden = !replace;
      });
      document.querySelectorAll("[data-replace-confirm]").forEach(function (button) {
        if (replace) {
          button.setAttribute("data-confirm", button.getAttribute("data-replace-confirm"));
        } else {
          button.removeAttribute("data-confirm");
        }
      });
    };
    importModes.forEach(function (radio) {
      radio.addEventListener("change", applyImportMode);
    });
    applyImportMode();
  }

  // --- database and collection pickers --------------------------------------

  var source = document.querySelector("[data-source]");
  var database = document.querySelector("[data-database]");
  var collection = document.querySelector("[data-collection]");

  // The account picker's value is "engine:alias". Choosing an account of the
  // other engine relabels the namespace fields, swaps the filter's language
  // and hides what only MongoDB has. The server renders the saved state, so
  // this only matters for a change made on the page.
  var applyEngine = function () {
    if (!source) return;
    var engine = source.value.indexOf("postgres:") === 0 ? "postgres" : "mongodb";
    document.querySelectorAll("[data-engine-only]").forEach(function (el) {
      el.hidden = el.getAttribute("data-engine-only") !== engine;
    });
    document.querySelectorAll("[data-label-" + engine + "]").forEach(function (el) {
      el.textContent = el.getAttribute("data-label-" + engine);
    });
    var filter = document.querySelector("[data-filter]");
    if (filter) filter.placeholder = filter.getAttribute("data-placeholder-" + engine) || "";
    if (database) {
      database.required = engine !== "postgres";
      database.placeholder = engine === "postgres" ? "public" : "";
    }
  };
  if (source) {
    source.addEventListener("change", applyEngine);
    applyEngine();
  }

  // Each name field becomes a combobox: opening it lists every name, typing
  // narrows the list, and a name that is not listed is still accepted. A
  // <datalist> cannot do this: it hides everything that does not match the
  // name already in the field. Without this script they are plain text fields.
  //
  // request() returns {url, key} to look up, or {message} when it cannot yet.
  var combobox = function (input, request) {
    var known = {};      // url -> names, shown while a fresh lookup runs
    var failed = {};     // url -> why the last lookup did not work
    var active = -1;
    var filtering = false;
    var choosing = false;

    var wrap = document.createElement("div");
    wrap.className = "combo";
    input.parentNode.insertBefore(wrap, input);
    wrap.appendChild(input);

    var popup = document.createElement("div");
    popup.className = "combo-popup";
    popup.hidden = true;
    var list = document.createElement("div");
    list.id = input.id + "-listbox";
    list.setAttribute("role", "listbox");
    var label = document.querySelector('label[for="' + input.id + '"]');
    if (label) {
      label.id = label.id || input.id + "-label";
      list.setAttribute("aria-labelledby", label.id);
    }
    var status = document.createElement("p");
    status.className = "combo-status";
    status.setAttribute("role", "status");
    popup.appendChild(list);
    popup.appendChild(status);
    wrap.appendChild(popup);

    input.setAttribute("role", "combobox");
    input.setAttribute("aria-autocomplete", "list");
    input.setAttribute("aria-expanded", "false");
    input.setAttribute("aria-controls", list.id);

    var setActive = function (index) {
      active = index;
      [].forEach.call(list.children, function (option, i) {
        option.classList.toggle("active", i === index);
      });
      var option = list.children[index];
      if (option) {
        input.setAttribute("aria-activedescendant", option.id);
        option.scrollIntoView({ block: "nearest" });
      } else {
        input.removeAttribute("aria-activedescendant");
      }
    };

    var render = function () {
      var wanted = request();
      var typed = input.value.trim();
      var names = (wanted.url && known[wanted.url]) || [];
      var shown = !filtering ? names : names.filter(function (name) {
        return name.toLowerCase().indexOf(typed.toLowerCase()) >= 0;
      });

      list.textContent = "";
      shown.forEach(function (name, i) {
        var option = document.createElement("div");
        option.id = list.id + "-" + i;
        option.className = "combo-option";
        option.setAttribute("role", "option");
        option.setAttribute("aria-selected", name === typed ? "true" : "false");
        option.textContent = name;
        list.appendChild(option);
      });
      list.hidden = !shown.length;

      var message = "";
      if (wanted.message) message = wanted.message;
      else if (failed[wanted.url]) message = "Could not load the list: " + failed[wanted.url] + " You can still type a name.";
      else if (!known[wanted.url]) message = "Loading…";
      else if (!names.length) message = "Nothing found. You can still type a name.";
      else if (!shown.length) message = "No match. The name will be used as typed.";
      status.textContent = message;
      status.hidden = !message;

      setActive(filtering ? -1 : shown.indexOf(typed));
    };

    var load = function () {
      var wanted = request();
      if (!wanted.url) return;
      var settle = function (names, error) {
        var before = JSON.stringify([known[wanted.url], failed[wanted.url]]);
        if (names) known[wanted.url] = names;
        failed[wanted.url] = error;
        // The account or database may have changed while this was running, and
        // an unchanged list must not lose the highlighted option.
        if (popup.hidden || request().url !== wanted.url) return;
        if (JSON.stringify([known[wanted.url], error]) !== before) render();
      };
      fetch(wanted.url)
        .then(function (r) { return r.json(); })
        .then(function (body) {
          if (body.error) settle(null, String(body.error).replace(/[.\s]*$/, "."));
          else settle(body[wanted.key] || []);
        })
        .catch(function () { settle(null, "the lookup failed."); });
    };

    var open = function () {
      if (!popup.hidden) return;
      popup.hidden = false;
      input.setAttribute("aria-expanded", "true");
      var box = input.getBoundingClientRect();
      var below = window.innerHeight - box.bottom;
      popup.classList.toggle("above", below < 300 && box.top > below);
      render();
      load();
    };

    var close = function () {
      popup.hidden = true;
      filtering = false;
      input.setAttribute("aria-expanded", "false");
      input.removeAttribute("aria-activedescendant");
    };

    var choose = function (name) {
      input.value = name;
      close();
      // The file name preview and the unsaved-changes check listen for these.
      choosing = true;
      input.dispatchEvent(new Event("input", { bubbles: true }));
      input.dispatchEvent(new Event("change", { bubbles: true }));
      choosing = false;
    };

    input.addEventListener("click", function () {
      if (popup.hidden) open(); else close();
    });
    input.addEventListener("input", function () {
      if (choosing) return;
      filtering = input.value.trim() !== "";
      if (popup.hidden) open(); else render();
    });
    input.addEventListener("blur", close);
    input.addEventListener("keydown", function (event) {
      if (event.isComposing) return;
      var count = list.children.length;
      if (event.key === "ArrowDown" || event.key === "ArrowUp") {
        event.preventDefault();
        if (popup.hidden) { open(); return; }
        if (!count) return;
        if (event.key === "ArrowDown") setActive((active + 1) % count);
        else setActive(active <= 0 ? count - 1 : active - 1);
      } else if (event.key === "Enter" && !popup.hidden && list.children[active]) {
        event.preventDefault();
        choose(list.children[active].textContent);
      } else if (event.key === "Escape" && !popup.hidden) {
        event.preventDefault();
        close();
      }
    });
    // Keeps focus in the field, so a click in the list (or on its scrollbar)
    // does not blur it and close the list first.
    popup.addEventListener("mousedown", function (event) { event.preventDefault(); });
    popup.addEventListener("click", function (event) {
      var option = event.target.closest(".combo-option");
      if (option) choose(option.textContent);
    });
  };

  if (source && database && collection) {
    var lookup = "/api/collections?source=";

    combobox(database, function () {
      if (!source.value) return { message: "Choose an account first." };
      return { url: lookup + encodeURIComponent(source.value), key: "databases" };
    });

    combobox(collection, function () {
      if (!source.value) return { message: "Choose an account first." };
      // A blank schema means public, as its placeholder says.
      var name = database.value.trim() || database.placeholder;
      if (!name) return { message: "Choose a database first." };
      return {
        url: lookup + encodeURIComponent(source.value) + "&database=" + encodeURIComponent(name),
        key: "collections"
      };
    });
  }
})();
