"use strict";

const $ = (sel, root = document) => root.querySelector(sel);
const el = (tag, attrs = {}, ...children) => {
  const node = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (k === "class") node.className = v;
    else if (k.startsWith("on")) node.addEventListener(k.slice(2), v);
    else if (v !== undefined && v !== null) node.setAttribute(k, v);
  }
  node.append(...children);
  return node;
};
const SVG_NS = "http://www.w3.org/2000/svg";
const svg = (tag, attrs = {}, text) => {
  const node = document.createElementNS(SVG_NS, tag);
  for (const [k, v] of Object.entries(attrs)) node.setAttribute(k, v);
  if (text !== undefined) node.textContent = text;
  return node;
};
const clone = (o) => JSON.parse(JSON.stringify(o));
const round = (v, d = 2) => Math.round(v * 10 ** d) / 10 ** d;
const HP_FACTOR = 7120.9; // Nm * rpm / 7120.9 = mechanical hp

/* ---------- field catalogue ---------- */
const ENGINE_FIELDS = [
  ["limiter", "Limitador, rpm", { step: 50, min: 500 }],
  ["minimum", "Ralentí, rpm", { step: 50, min: 0 }],
  ["inertia", "Inercia del motor, kg·m²", { step: 0.005, min: 0 }],
  ["limiter_hz", "Frecuencia de corte del limitador, Hz", { step: 1, min: 0 }],
  ["rpm_damage_threshold", "Daño por sobrerrégimen desde, rpm", { step: 50, min: 0 }],
  ["turbo_damage_threshold", "Daño por presión de turbo desde, bar", { step: 0.05, min: 0 }],
];
const TURBO_FIELDS = [
  ["max_boost", "Presión máxima, bar", { step: 0.01, min: 0, range: [0, 4] }],
  ["wastegate", "Wastegate, bar", { step: 0.01, min: 0 }],
  ["display_max_boost", "Máximo del manómetro, bar", { step: 0.01, min: 0 }],
  ["reference_rpm", "Presión plena a, rpm", { step: 50, min: 1 }],
  ["gamma", "Gamma de la curva de presión", { step: 0.1, min: 0 }],
  ["lag_up", "Retardo de carga", { step: 0.001, min: 0, max: 1 }],
  ["lag_dn", "Retardo de descarga", { step: 0.001, min: 0, max: 1 }],
];
const DRIVE_FIELDS = [
  ["final", "Grupo final", { step: 0.001, min: 0.1, range: [1.5, 7], wide: true }],
  ["reverse", "Marcha atrás", { step: 0.001 }],
  ["shift_up_ms", "Tiempo de subida de marcha, ms", { step: 10, min: 0 }],
  ["shift_dn_ms", "Tiempo de bajada de marcha, ms", { step: 10, min: 0 }],
  ["diff_power", "Bloqueo del diferencial, aceleración", { step: 0.01, min: 0, max: 1 }],
  ["diff_coast", "Bloqueo del diferencial, retención", { step: 0.01, min: 0, max: 1 }],
  ["diff_preload", "Precarga del diferencial, Nm", { step: 5, min: 0 }],
  ["clutch_max_torque", "Capacidad del embrague, Nm", { step: 10, min: 0 }],
  ["auto_shift_up", "Cambio automático, sube a rpm", { step: 50, min: 0 }],
  ["auto_shift_down", "Cambio automático, baja a rpm", { step: 50, min: 0 }],
];
const CAR_FIELDS = [
  ["mass", "Masa total con piloto, kg", { step: 5, min: 1, range: [300, 3000], wide: true }],
  ["fuel", "Combustible inicial, l", { step: 1, min: 0 }],
  ["max_fuel", "Capacidad del depósito, l", { step: 1, min: 0 }],
];

/* ---------- state ---------- */
const state = {
  cars: [],
  carId: null,
  car: null,      // server payload
  orig: null,     // tuning as loaded
  t: null,        // working tuning (curve held separately)
  curveBase: [],  // [[rpm, nm]] before multiplier
  mult: 1,
  file: null,
};

async function api(path, opts = {}) {
  const res = await fetch(path, {
    ...opts,
    headers: { "Content-Type": "application/json" },
    body: opts.body ? JSON.stringify(opts.body) : undefined,
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    const err = new Error(data.error || `La solicitud falló (${res.status})`);
    err.needsSetup = !!data.needs_setup;
    throw err;
  }
  return data;
}

let toastTimer;
function toast(message, isError = false) {
  const t = $("#toast");
  t.textContent = message.charAt(0).toUpperCase() + message.slice(1);
  t.classList.toggle("error", isError);
  t.classList.add("show");
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => t.classList.remove("show"), isError ? 7000 : 4000);
}

/* ---------- physics helpers ---------- */
function effectiveCurve() {
  if (state.mult === 1) return clone(state.curveBase);
  return state.curveBase.map(([r, n]) => [r, round(n * state.mult, 2)]);
}

function boostAt(rpm, turbos) {
  let total = 0;
  for (const tb of turbos || []) {
    if (!tb.max_boost || !tb.reference_rpm) continue;
    const ramp = Math.min(1, Math.pow(Math.max(rpm, 0) / tb.reference_rpm, tb.gamma || 1));
    let b = tb.max_boost * ramp;
    if (tb.wastegate) b = Math.min(b, tb.wastegate);
    total += b;
  }
  return total;
}

function dynoPoints(curve, turbos, withBoost) {
  return curve
    .filter(([r]) => r >= 0)
    .map(([r, n]) => {
      const nm = withBoost ? n * (1 + boostAt(r, turbos)) : n;
      return { rpm: r, nm, hp: (nm * r) / HP_FACTOR };
    });
}

function peaks(points, limiter) {
  const inRange = points.filter((p) => !limiter || p.rpm <= limiter);
  const src = inRange.length ? inRange : points;
  const best = (key) => src.reduce((a, b) => (b[key] > a[key] ? b : a), src[0] || { rpm: 0, nm: 0, hp: 0 });
  return { hp: best("hp"), nm: best("nm") };
}

function wheelRadius(t) {
  const r = t.tyres.radius;
  const tr = t.drivetrain.traction;
  return (tr === "FWD" ? r.front : r.rear) || r.rear || r.front || 0.3;
}

function speedKmh(rpm, gear, final, radius) {
  if (!gear || !final) return 0;
  return ((rpm / (gear * final)) * 2 * Math.PI * radius * 60) / 1000;
}

/* ---------- loading ---------- */
async function loadCars() {
  try {
    const data = await api("/api/cars");
    state.cars = data.cars;
    $("#carsDir").textContent = data.cars_dir;
    $("#setup").hidden = true;
    if (!state.carId) $("#empty").hidden = false;
    renderCarList();
  } catch (e) {
    if (e.needsSetup) showSetup();
    else toast(e.message, true);
  }
}

/* ---------- cars folder setup ---------- */
// The Windows app binds window.pick_folder() to the native folder picker.
function hasNativeBridge() {
  return typeof window.pick_folder === "function";
}

async function showSetup() {
  if (isDirty() && !confirm("¿Descartar los cambios sin guardar de este coche?")) return;
  state.carId = null; state.car = null; state.t = null; state.orig = null;
  $("#workspace").hidden = true;
  $("#empty").hidden = true;
  $("#savebar").hidden = true;
  $("#setup").hidden = false;
  $("#browseBtn").hidden = !hasNativeBridge();
  try {
    const cfg = await api("/api/config");
    $("#setupPath").value = cfg.cars_dir || "";
  } catch (e) { /* keep whatever is typed */ }
  $("#setupPath").focus();
}

$("#setupForm").addEventListener("submit", async (e) => {
  e.preventDefault();
  try {
    await api("/api/config", { method: "POST", body: { cars_dir: $("#setupPath").value } });
    await loadCars();
checkUpdates();
    toast("Carpeta de coches guardada.");
  } catch (err) {
    toast(err.message, true);
  }
});
$("#browseBtn").addEventListener("click", async () => {
  try {
    const folder = await window.pick_folder();
    if (folder) $("#setupPath").value = folder;
  } catch (err) {
    toast(String(err), true);
  }
});
$("#changeDir").addEventListener("click", showSetup);


/* ---------- garage: brands and cars ---------- */
const ALL_BRANDS = "";
const NO_BRAND = "Sin marca";
state.brand = localStorage.getItem("brand") || ALL_BRANDS;

const badgeUrl = (carId) => `/api/cars/${encodeURIComponent(carId)}/badge`;
const brandOf = (c) => (c.brand || "").trim() || NO_BRAND;
const brandKey = (b) => b.toLocaleLowerCase("es");

function badgeImg(carId, cls) {
  return el("img", { class: cls, src: badgeUrl(carId), alt: "", loading: "lazy", decoding: "async" });
}

// One entry per brand (case-insensitive), with the first car that has a badge.
function brandIndex() {
  const brands = new Map();
  for (const c of state.cars) {
    const name = brandOf(c);
    const key = brandKey(name);
    const b = brands.get(key) || { key, name, count: 0, badgeCar: null };
    b.count++;
    if (!b.badgeCar && c.has_badge) b.badgeCar = c.id;
    brands.set(key, b);
  }
  return [...brands.values()].sort((a, b) =>
    (a.name === NO_BRAND) - (b.name === NO_BRAND) || a.name.localeCompare(b.name, "es"));
}

function selectBrand(key) {
  state.brand = key;
  localStorage.setItem("brand", key);
  renderCarList();
}

function brandTile(key, label, count, content) {
  const selected = state.brand === key;
  return el("button", {
    type: "button", class: "brand-tile", role: "option", "aria-selected": String(selected),
    title: `${label} (${count})`, onclick: () => selectBrand(key),
  }, el("span", { class: "brand-logo" }, content), el("span", { class: "brand-name" }, label));
}

function renderBrands() {
  const brands = brandIndex();
  if (state.brand && !brands.some((b) => b.key === state.brand)) state.brand = ALL_BRANDS;
  $("#brandCount").textContent = String(brands.length);
  $("#brandGrid").replaceChildren(
    brandTile(ALL_BRANDS, "Todas", state.cars.length, el("span", { class: "brand-all" }, String(state.cars.length))),
    ...brands.map((b) => brandTile(b.key, b.name, b.count, b.badgeCar
      ? badgeImg(b.badgeCar, "brand-img")
      : el("span", { class: "brand-initials" }, b.name.slice(0, 2)))));
}

function renderCarList() {
  renderBrands();
  const q = $("#search").value.trim().toLowerCase();
  const list = $("#carList");
  list.replaceChildren();
  const cars = state.cars
    .filter((c) => !state.brand || brandKey(brandOf(c)) === state.brand)
    .filter((c) => !q || c.name.toLowerCase().includes(q) || c.id.toLowerCase().includes(q) || brandOf(c).toLowerCase().includes(q))
    .sort((a, b) => a.name.localeCompare(b.name, "es"));
  $("#carCount").textContent = String(cars.length);
  if (!cars.length) {
    list.append(el("li", { class: "car-empty" }, q ? "Ningún coche coincide con la búsqueda." : "No hay coches con data.acd en esta carpeta."));
    return;
  }
  for (const c of cars) {
    list.append(
      el("li", {
          role: "option", tabindex: "0", "aria-selected": String(c.id === state.carId),
          onclick: () => openCar(c.id),
          onkeydown: (e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); openCar(c.id); } },
        },
        c.has_badge ? badgeImg(c.id, "car-list-badge") : el("span", { class: "car-list-badge none" }),
        el("span", { class: "car-text" }, c.name, el("span", { class: "cid" }, c.id)),
        c.has_backup ? el("span", { class: "modded", title: "Existe una copia del original" }, "modificado") : ""
      )
    );
  }
}

async function openCar(id) {
  if (isDirty() && !confirm("¿Descartar los cambios sin guardar de este coche?")) return;
  try {
    const car = await api(`/api/cars/${encodeURIComponent(id)}`);
    state.carId = id;
    setCar(car);
    renderCarList();
  } catch (e) {
    toast(e.message, true);
  }
}

function setCar(car) {
  state.car = car;
  state.file = null;
  $("#empty").hidden = true;
  $("#setup").hidden = true;
  $("#workspace").hidden = false;
  const tuning = car.tuning;
  $("#tuningError").hidden = !car.tuning_error;
  $("#tuningError").textContent = car.tuning_error
    ? `Los paneles de ajuste no están disponibles: ${car.tuning_error}. Puedes editar los archivos en la pestaña Archivos.`
    : "";
  $("#carId").textContent = car.id;
  const info = state.cars.find((c) => c.id === car.id);
  $("#carBadge").hidden = !(info && info.has_badge);
  if (info && info.has_badge) $("#carBadge").src = badgeUrl(car.id);
  $("#carSource").textContent = car.source === "acd" ? "data.acd" : "carpeta data";
  const ui = car.ui_specs;
  $("#uiSpecs").textContent = ui
    ? `El menú del juego muestra ${[ui.bhp, ui.torque, ui.weight].filter(Boolean).join(", ")}`
    : "No hay ui_car.json, así que no se pueden actualizar los datos del menú del juego.";
  $("#updateUiLabel").hidden = !ui;
  $("#saveBtn").textContent = car.source === "acd" ? "Guardar en data.acd" : "Guardar en la carpeta data";
  $("#exportBtn").hidden = car.source !== "acd";
  renderFileList();
  $("#versionDiff").hidden = true;
  loadVersions();

  if (!tuning) {
    state.orig = state.t = null;
    $("#carName").textContent = car.id;
    $("#readout").replaceChildren();
    for (const p of ["engine", "gearbox", "chassis"]) $(`[data-panel=${p}]`).hidden = true;
    selectTab("files");
    updateSavebar();
    return;
  }
  state.orig = clone(tuning);
  state.t = clone(tuning);
  state.curveBase = clone(tuning.engine.power_curve);
  state.mult = 1;
  $("#carName").textContent = tuning.car.screen_name || car.id;
  renderForms();
  if ($(".tabs [aria-selected=true]").dataset.tab === "files" && !state.file) selectTab("engine");
  else selectTab($(".tabs [aria-selected=true]").dataset.tab);
  update();
}

/* ---------- forms ---------- */
function numberField(obj, key, label, opts = {}, origVal) {
  const input = el("input", {
    type: "number", step: opts.step ?? "any", min: opts.min, max: opts.max,
    value: obj[key] ?? "", placeholder: obj[key] == null ? "sin definir" : undefined,
  });
  const wrap = el("label", { class: `field${opts.wide ? " wide" : ""}` }, el("span", {}, label));
  let range;
  if (opts.range) {
    range = el("input", { type: "range", min: opts.range[0], max: opts.range[1], step: opts.step, value: obj[key] ?? opts.range[0], "aria-label": label });
    range.addEventListener("input", () => { obj[key] = Number(range.value); input.value = range.value; mark(); update(); });
    wrap.append(range);
  }
  wrap.append(input);
  const mark = () => input.classList.toggle("edited", obj[key] !== origVal);
  input.addEventListener("input", () => {
    const v = input.value === "" ? null : Number(input.value);
    obj[key] = Number.isFinite(v) ? v : null;
    if (range && obj[key] != null) range.value = obj[key];
    mark();
    update();
  });
  return wrap;
}

function renderForms() {
  const { t, orig } = state;

  $("#engineFields").replaceChildren(
    ...ENGINE_FIELDS.filter(([k]) => orig.engine[k] != null).map(([k, l, o]) => numberField(t.engine, k, l, o, orig.engine[k]))
  );

  $("#turboGroup").hidden = !t.engine.turbos.length;
  $("#turboFields").replaceChildren(
    ...t.engine.turbos.map((tb, i) =>
      el("div", { class: "turbo" },
        t.engine.turbos.length > 1 ? el("h4", {}, `Turbo ${i + 1}`) : "",
        el("div", { class: "fields" },
          ...TURBO_FIELDS.filter(([k]) => orig.engine.turbos[i][k] != null)
            .map(([k, l, o]) => numberField(tb, k, l, { ...o, wide: !!o.range }, orig.engine.turbos[i][k])))
      )
    )
  );

  $("#curveFile").textContent = t.engine.power_curve_file;
  $("#mult").value = 1;
  renderCurveTable();

  $("#traction").value = t.drivetrain.traction;
  $("#driveFields").replaceChildren(
    ...DRIVE_FIELDS.filter(([k]) => orig.drivetrain[k] != null).map(([k, l, o]) => numberField(t.drivetrain, k, l, o, orig.drivetrain[k]))
  );
  renderGears();

  $("#carFields").replaceChildren(
    ...CAR_FIELDS.filter(([k]) => orig.car[k] != null).map(([k, l, o]) => numberField(t.car, k, l, o, orig.car[k]))
  );
  const r = t.tyres.radius;
  $("#tyreInfo").textContent = r.front || r.rear
    ? `Radio delantero ${r.front ?? "?"} m, radio trasero ${r.rear ?? "?"} m. Las velocidades usan las ruedas motrices. Para cambiar compuestos, edita tyres.ini en la pestaña Archivos.`
    : "tyres.ini no define el radio; las velocidades suponen 0,3 m.";
}

function renderGears() {
  const d = state.t.drivetrain;
  $("#gearCount").textContent = d.gears.length;
  $("#gearMinus").disabled = d.gears.length <= 1;
  $("#gearPlus").disabled = d.gears.length >= 10;
  $("#gearFields").replaceChildren(
    ...d.gears.map((g, i) => {
      const orig = state.orig.drivetrain.gears[i];
      const num = el("input", { type: "number", step: "0.001", min: "0.1", value: g, "aria-label": `Relación de la marcha ${i + 1}` });
      const range = el("input", { type: "range", min: "0.4", max: "5", step: "0.001", value: g, "aria-label": `Deslizador de la marcha ${i + 1}` });
      const mark = () => num.classList.toggle("edited", d.gears[i] !== orig);
      num.addEventListener("input", () => { const v = Number(num.value); if (v > 0) { d.gears[i] = v; range.value = v; mark(); update(); } });
      range.addEventListener("input", () => { d.gears[i] = Number(range.value); num.value = range.value; mark(); update(); });
      mark();
      return el("div", { class: "gear-row" }, el("b", {}, String(i + 1)), range, num, el("span", { class: "vmax", "data-gear": i }));
    })
  );
}

function renderCurveTable() {
  const body = $("#curveBody");
  body.replaceChildren();
  state.curveBase.forEach((pt, i) => {
    const eff = round(pt[1] * state.mult, 2);
    const hpCell = el("td", { class: "hp" }, pt[0] > 0 ? String(round((eff * pt[0]) / HP_FACTOR, 1)) : "");
    const rpm = el("input", { type: "number", step: "50", value: pt[0], "aria-label": `Punto ${i + 1}, rpm` });
    const nm = el("input", { type: "number", step: "1", value: eff, "aria-label": `Punto ${i + 1}, torque` });
    const refreshHp = () => { hpCell.textContent = pt[0] > 0 ? String(round((pt[1] * state.mult * pt[0]) / HP_FACTOR, 1)) : ""; };
    rpm.addEventListener("change", () => { pt[0] = Number(rpm.value); state.curveBase.sort((a, b) => a[0] - b[0]); renderCurveTable(); update(); });
    nm.addEventListener("input", () => { pt[1] = Number(nm.value) / state.mult; refreshHp(); update(); });
    const del = el("button", {
      type: "button", "aria-label": `Quitar el punto de ${pt[0]} rpm`, title: "Quitar punto",
      onclick: () => { if (state.curveBase.length > 2) { state.curveBase.splice(i, 1); renderCurveTable(); update(); } },
    }, "✕");
    body.append(el("tr", {}, el("td", {}, rpm), el("td", {}, nm), hpCell, el("td", {}, del)));
  });
}

/* ---------- derived views ---------- */
function update() {
  if (!state.t) return;
  state.t.engine.power_curve = effectiveCurve();
  $("#multOut").textContent = `${Math.round(state.mult * 100)}%`;
  renderReadout();
  drawDyno();
  drawGears();
  updateSavebar();
}

function stats(t, curve) {
  const withBoost = $("#withBoost").checked;
  const pts = dynoPoints(curve, t.engine.turbos, withBoost);
  const pk = peaks(pts, t.engine.limiter);
  const gears = t.drivetrain.gears;
  const radius = wheelRadius(t);
  const top = Math.max(0, ...gears.map((g) => speedKmh(t.engine.limiter, g, t.drivetrain.final, radius)));
  return { pk, top, mass: t.car.mass, pts };
}

function renderReadout() {
  const cur = stats(state.t, state.t.engine.power_curve);
  const old = stats(state.orig, state.orig.engine.power_curve);
  const items = [
    ["Potencia máxima", Math.round(cur.pk.hp.hp), `hp @ ${cur.pk.hp.rpm}`, Math.round(old.pk.hp.hp)],
    ["Torque máximo", Math.round(cur.pk.nm.nm), `Nm @ ${cur.pk.nm.rpm}`, Math.round(old.pk.nm.nm)],
    ["Masa", cur.mass ?? "?", "kg", old.mass],
    ["Peso/potencia", cur.pk.hp.hp ? round(cur.mass / cur.pk.hp.hp, 2) : "?", "kg/hp", old.pk.hp.hp ? round(old.mass / old.pk.hp.hp, 2) : "?"],
    ["Velocidad al limitador", Math.round(cur.top), "km/h", Math.round(old.top)],
  ];
  $("#readout").replaceChildren(
    ...items.map(([label, value, unit, was]) =>
      el("div", { class: value !== was ? "changed" : "", title: value !== was ? `Antes: ${was}` : "" },
        el("dt", {}, label), el("dd", {}, String(value), el("small", {}, unit))))
  );
}

function niceMax(v) {
  if (v <= 0) return 1;
  const p = 10 ** Math.floor(Math.log10(v));
  return Math.ceil(v / p * 2) / 2 * p;
}

function drawDyno() {
  const box = $("#dynoChart");
  const W = box.clientWidth || 800, H = box.clientHeight || 340;
  box.setAttribute("viewBox", `0 0 ${W} ${H}`);
  box.replaceChildren();
  const m = { l: 50, r: 54, t: 14, b: 28 };
  const cur = stats(state.t, state.t.engine.power_curve).pts;
  const old = stats(state.orig, state.orig.engine.power_curve).pts;
  const limiter = state.t.engine.limiter || 0;
  const all = cur.concat(old);
  if (!all.length) return;
  const xMax = niceMax(Math.max(limiter * 1.08, ...all.filter((p) => p.nm > 0).map((p) => p.rpm)));
  const nmMax = niceMax(Math.max(...all.map((p) => p.nm)) * 1.1);
  const hpMax = niceMax(Math.max(...all.map((p) => p.hp)) * 1.1);
  const x = (r) => m.l + (r / xMax) * (W - m.l - m.r);
  const yN = (v) => H - m.b - (Math.max(v, 0) / nmMax) * (H - m.t - m.b);
  const yH = (v) => H - m.b - (Math.max(v, 0) / hpMax) * (H - m.t - m.b);

  const axis = svg("g", { class: "axis" });
  for (let i = 0; i <= 5; i++) {
    const yy = m.t + (i / 5) * (H - m.t - m.b);
    axis.append(svg("line", { x1: m.l, x2: W - m.r, y1: yy, y2: yy, class: "gridline" }));
    axis.append(svg("text", { x: m.l - 6, y: yy + 4, "text-anchor": "end", fill: "var(--torque)" }, Math.round(nmMax * (1 - i / 5))));
    axis.append(svg("text", { x: W - m.r + 6, y: yy + 4, fill: "var(--power)" }, Math.round(hpMax * (1 - i / 5))));
  }
  const step = xMax > 12000 ? 2000 : 1000;
  for (let r = 0; r <= xMax; r += step) {
    axis.append(svg("text", { x: x(r), y: H - 8, "text-anchor": "middle" }, r));
  }
  box.append(axis);

  const path = (pts, y) => pts.filter((p) => p.rpm <= xMax).map((p, i) => `${i ? "L" : "M"}${x(p.rpm).toFixed(1)},${y(p).toFixed(1)}`).join("");
  box.append(svg("path", { d: path(old, (p) => yN(p.nm)), class: "curve torque ghost" }));
  box.append(svg("path", { d: path(old, (p) => yH(p.hp)), class: "curve power ghost" }));
  box.append(svg("path", { d: path(cur, (p) => yN(p.nm)), class: "curve torque" }));
  box.append(svg("path", { d: path(cur, (p) => yH(p.hp)), class: "curve power" }));

  if (limiter) {
    box.append(svg("line", { x1: x(limiter), x2: x(limiter), y1: m.t, y2: H - m.b, class: "limiter" }));
    box.append(svg("text", { x: x(limiter) - 6, y: m.t + 12, "text-anchor": "end", class: "limiter-label" }, `Limitador ${limiter}`));
  }
  const pk = peaks(cur, limiter);
  box.append(svg("circle", { cx: x(pk.hp.rpm), cy: yH(pk.hp.hp), r: 4.5, fill: "var(--power)" }));
  box.append(svg("text", { x: x(pk.hp.rpm), y: yH(pk.hp.hp) - 10, "text-anchor": "middle", class: "peak", fill: "var(--power)" }, `${Math.round(pk.hp.hp)} hp`));
  box.append(svg("circle", { cx: x(pk.nm.rpm), cy: yN(pk.nm.nm), r: 4.5, fill: "var(--torque)" }));
  box.append(svg("text", { x: x(pk.nm.rpm), y: yN(pk.nm.nm) - 10, "text-anchor": "middle", class: "peak", fill: "var(--torque)" }, `${Math.round(pk.nm.nm)} Nm`));
}

function drawGears() {
  const box = $("#gearChart");
  const W = box.clientWidth || 800, H = box.clientHeight || 340;
  box.setAttribute("viewBox", `0 0 ${W} ${H}`);
  box.replaceChildren();
  const t = state.t;
  const lim = t.engine.limiter || 7000;
  const radius = wheelRadius(t);
  const gears = t.drivetrain.gears;
  const vmax = gears.map((g) => speedKmh(lim, g, t.drivetrain.final, radius));
  document.querySelectorAll(".vmax").forEach((s) => { s.textContent = `${Math.round(vmax[s.dataset.gear] || 0)} km/h`; });
  if (!gears.length) return;

  const m = { l: 50, r: 20, t: 22, b: 28 };
  const xMax = niceMax(Math.max(...vmax) * 1.05);
  const yMax = niceMax(lim * 1.08);
  const x = (v) => m.l + (v / xMax) * (W - m.l - m.r);
  const y = (r) => H - m.b - (r / yMax) * (H - m.t - m.b);

  const axis = svg("g", { class: "axis" });
  for (let i = 0; i <= 4; i++) {
    const r = (yMax / 4) * i;
    axis.append(svg("line", { x1: m.l, x2: W - m.r, y1: y(r), y2: y(r), class: "gridline" }));
    axis.append(svg("text", { x: m.l - 6, y: y(r) + 4, "text-anchor": "end" }, Math.round(r)));
  }
  const vStep = xMax > 300 ? 50 : xMax > 120 ? 25 : 10;
  for (let v = 0; v <= xMax; v += vStep) axis.append(svg("text", { x: x(v), y: H - 8, "text-anchor": "middle" }, v));
  box.append(axis);
  box.append(svg("line", { x1: m.l, x2: W - m.r, y1: y(lim), y2: y(lim), class: "limiter" }));

  let d = `M${x(0)},${y(0)}`;
  gears.forEach((g, i) => {
    box.append(svg("line", { x1: x(0), y1: y(0), x2: x(vmax[i]), y2: y(lim), stroke: "var(--line)" }));
    d += `L${x(vmax[i]).toFixed(1)},${y(lim).toFixed(1)}`;
    if (i + 1 < gears.length) d += `L${x(vmax[i]).toFixed(1)},${y((lim * gears[i + 1]) / g).toFixed(1)}`;
    box.append(svg("text", { x: x(vmax[i]), y: y(lim) - 8, "text-anchor": "middle", class: "gear-label" }, String(i + 1)));
  });
  box.append(svg("path", { d, class: "gear-line" }));
}

/* ---------- dirty tracking and saving ---------- */
function payload() {
  const t = clone(state.t);
  t.engine.power_curve = effectiveCurve();
  return t;
}

function isDirty() {
  return !!state.t && JSON.stringify(payload()) !== JSON.stringify(state.orig);
}

function updateSavebar() {
  $("#savebar").hidden = !isDirty();
}

async function save() {
  if (!isDirty()) return;
  const btn = $("#saveBtn");
  btn.disabled = true;
  const hadBackup = state.car.has_backup;
  try {
    const car = await api(`/api/cars/${encodeURIComponent(state.carId)}/tuning`, {
      method: "POST", body: { tuning: payload(), update_ui: !!carHasUi() && $("#updateUi").checked },
    });
    setCar(car);
    markCarTuned(car);
    if (car.ui_warning) return toast(car.ui_warning, true);
    toast(car.source === "acd"
      ? `Guardado en data.acd.${!hadBackup && car.has_backup ? " El original se conserva como data.acd.bak." : ""}`
      : "Guardado en la carpeta data.");
  } catch (e) {
    toast(e.message, true);
  } finally {
    btn.disabled = false;
  }
}

function carHasUi() {
  return state.car && state.car.ui_specs;
}

function markCarTuned(car) {
  const entry = state.cars.find((c) => c.id === car.id);
  if (entry) entry.has_backup = car.has_backup;
  renderCarList();
}

/* ---------- files tab ---------- */
function renderFileList() {
  $("#fileList").replaceChildren(
    ...state.car.files.map((f) =>
      el("li", {}, el("button", { type: "button", "aria-current": String(f === state.file), onclick: () => openFile(f) }, f)))
  );
  if (!state.file) {
    $("#fileName").textContent = "Elige un archivo";
    $("#fileText").value = "";
    $("#fileText").disabled = true;
    $("#saveFile").disabled = true;
  }
}

async function openFile(name) {
  try {
    const data = await api(`/api/cars/${encodeURIComponent(state.carId)}/files/${encodeURIComponent(name)}`);
    state.file = name;
    $("#fileName").textContent = name;
    $("#fileText").value = data.text;
    $("#fileText").disabled = false;
    $("#saveFile").disabled = false;
    renderFileList();
  } catch (e) {
    toast(e.message, true);
  }
}

async function saveFile() {
  if (isDirty()) return toast("Guarda o descarta primero los cambios de ajuste, para que las dos ediciones no se pisen.", true);
  try {
    const name = state.file;
    const car = await api(`/api/cars/${encodeURIComponent(state.carId)}/files/${encodeURIComponent(name)}`,
      { method: "PUT", body: { text: $("#fileText").value } });
    setCar(car);
    markCarTuned(car);
    await openFile(name);
    toast(`${name} guardado.`);
  } catch (e) {
    toast(e.message, true);
  }
}

/* ---------- versions ---------- */
const carUrl = (suffix = "") => `/api/cars/${encodeURIComponent(state.carId)}${suffix}`;

function formatDate(iso) {
  const d = new Date(iso);
  return isNaN(d) ? iso : d.toLocaleString("es-ES", { dateStyle: "medium", timeStyle: "short" });
}

function statsText(st) {
  if (!st) return "Sin datos de motor";
  return [`${st.hp} hp`, `${st.nm} Nm`, st.mass != null ? `${st.mass} kg` : null].filter(Boolean).join(", ");
}

async function loadVersions() {
  const id = state.carId;
  try {
    const data = await api(carUrl("/versions"));
    if (id === state.carId) renderVersions(data);
  } catch (e) {
    $("#versionList").replaceChildren(el("li", {}, e.message));
  }
}

function renderVersions(data) {
  const list = $("#versionList");
  list.replaceChildren();
  for (const v of data.versions) {
    const btn = (label, onclick, cls = "") => el("button", { type: "button", class: `ghost-btn small ${cls}`, onclick }, label);
    list.append(el("li", {},
      el("div", { class: "v-name" }, v.name, v.auto ? el("span", { class: "v-auto", title: "Guardada sola antes de restaurar" }, "automática") : ""),
      el("div", { class: "v-meta" }, `${formatDate(v.created)}. ${statsText(v.stats)}`),
      v.note ? el("div", { class: "v-note" }, v.note) : "",
      el("div", { class: "v-actions" },
        btn("Ver cambios", () => showVersionDiff(v)),
        btn("Restaurar", () => restoreVersion(v)),
        btn("Eliminar", () => deleteVersion(v), "danger"))));
  }
  if (data.has_original) {
    list.append(el("li", { class: "v-original" },
      el("div", { class: "v-name" }, "Original del juego"),
      el("div", { class: "v-meta" }, "El data.acd y ui_car.json de antes del primer guardado."),
      el("div", { class: "v-actions" },
        el("button", { type: "button", class: "ghost-btn small danger", onclick: restoreOriginal }, "Restaurar"))));
  }
  if (!list.children.length) {
    list.append(el("li", { class: "v-meta" }, "Aún no hay versiones. Guarda la primera para poder volver a este punto."));
  }
}

$("#versionForm").addEventListener("submit", async (e) => {
  e.preventDefault();
  if (isDirty()) return toast("Guarda o descarta los cambios antes: la versión copia el coche tal como está guardado.", true);
  try {
    const data = await api(carUrl("/versions"), {
      method: "POST", body: { name: $("#versionName").value, note: $("#versionNote").value },
    });
    $("#versionName").value = "";
    $("#versionNote").value = "";
    renderVersions(data);
    toast(`Versión «${data.created.name}» guardada.`);
  } catch (err) {
    toast(err.message, true);
  }
});

async function restoreVersion(v) {
  if (isDirty() && !confirm("¿Descartar los cambios sin guardar de este coche?")) return;
  if (!confirm(`¿Restaurar «${v.name}»? El estado actual se guardará antes como versión automática.`)) return;
  try {
    const car = await api(carUrl(`/versions/${encodeURIComponent(v.id)}/restore`), { method: "POST" });
    setCar(car);
    markCarTuned(car);
    toast(`Versión «${v.name}» restaurada. El estado anterior quedó guardado como versión automática.`);
  } catch (e) {
    toast(e.message, true);
  }
}

async function restoreOriginal() {
  if (isDirty() && !confirm("¿Descartar los cambios sin guardar de este coche?")) return;
  if (!confirm("¿Volver al data.acd y ui_car.json originales? El estado actual se guardará antes como versión automática.")) return;
  try {
    const car = await api(carUrl("/restore"), { method: "POST" });
    setCar(car);
    toast("Original restaurado. El estado anterior quedó guardado como versión automática.");
  } catch (e) {
    toast(e.message, true);
  }
}

async function deleteVersion(v) {
  if (!confirm(`¿Eliminar la versión «${v.name}»? No se puede deshacer.`)) return;
  try {
    renderVersions(await api(carUrl(`/versions/${encodeURIComponent(v.id)}`), { method: "DELETE" }));
    $("#versionDiff").hidden = true;
    toast(`Versión «${v.name}» eliminada.`);
  } catch (e) {
    toast(e.message, true);
  }
}

function fmt(v) {
  if (v == null) return "sin definir";
  return typeof v === "number" ? String(round(v, 3)) : String(v);
}

// Lists every value that differs between a version and the saved car.
function tuningDiff(from, to) {
  const rows = [];
  const add = (label, a, b) => { if (JSON.stringify(a) !== JSON.stringify(b)) rows.push([label, fmt(a), fmt(b)]); };
  const fields = (list, a, b) => list.forEach(([k, label]) => add(label, a[k], b[k]));
  const pa = stats(from, from.engine.power_curve).pk, pb = stats(to, to.engine.power_curve).pk;
  add("Potencia máxima, hp", Math.round(pa.hp.hp), Math.round(pb.hp.hp));
  add("Torque máximo, Nm", Math.round(pa.nm.nm), Math.round(pb.nm.nm));
  if (JSON.stringify(from.engine.power_curve) !== JSON.stringify(to.engine.power_curve)) {
    rows.push(["Curva de potencia", `distinta, ${from.engine.power_curve.length} puntos`, `${to.engine.power_curve.length} puntos`]);
  }
  fields(ENGINE_FIELDS, from.engine, to.engine);
  const turbos = Math.max(from.engine.turbos.length, to.engine.turbos.length);
  for (let i = 0; i < turbos; i++) {
    const prefix = turbos > 1 ? `Turbo ${i + 1}: ` : "Turbo: ";
    TURBO_FIELDS.forEach(([k, label]) => add(prefix + label.charAt(0).toLowerCase() + label.slice(1),
      (from.engine.turbos[i] || {})[k], (to.engine.turbos[i] || {})[k]));
  }
  add("Tracción", from.drivetrain.traction, to.drivetrain.traction);
  add("Número de marchas", from.drivetrain.gears.length, to.drivetrain.gears.length);
  const gears = Math.max(from.drivetrain.gears.length, to.drivetrain.gears.length);
  const gearAt = (g, i) => (i < g.length ? g[i] : "no existe");
  for (let i = 0; i < gears; i++) add(`Marcha ${i + 1}`, gearAt(from.drivetrain.gears, i), gearAt(to.drivetrain.gears, i));
  fields(DRIVE_FIELDS, from.drivetrain, to.drivetrain);
  fields(CAR_FIELDS, from.car, to.car);
  return rows;
}

async function showVersionDiff(v) {
  try {
    const data = await api(carUrl(`/versions/${encodeURIComponent(v.id)}`));
    const body = $("#versionDiffBody");
    $("#versionDiffTitle").textContent = `Cambios de «${v.name}» respecto al coche actual`;
    if (!data.tuning || !state.orig) {
      body.replaceChildren(el("p", { class: "hint" }, "No se pueden comparar: falta información del motor."));
    } else {
      const rows = tuningDiff(data.tuning, state.orig);
      body.replaceChildren(rows.length
        ? el("table", { class: "diff-table" },
            el("thead", {}, el("tr", {}, el("th", { scope: "col" }, "Valor"), el("th", { scope: "col" }, "En la versión"), el("th", { scope: "col" }, "Ahora"))),
            el("tbody", {}, ...rows.map(([l, a, b]) => el("tr", {}, el("td", {}, l), el("td", { class: "to" }, a), el("td", { class: "from" }, b)))))
        : el("p", { class: "hint" }, "Esta versión es igual al coche guardado ahora."));
      if (isDirty()) body.append(el("p", { class: "hint" }, "Se compara con lo guardado; los cambios sin guardar no cuentan."));
    }
    $("#versionDiff").hidden = false;
    $("#versionDiff").scrollIntoView({ block: "nearest" });
  } catch (e) {
    toast(e.message, true);
  }
}
$("#closeDiff").addEventListener("click", () => { $("#versionDiff").hidden = true; });

/* ---------- app updates ---------- */
let updateChecking = false;

async function checkUpdates(manual = false) {
  if (updateChecking) return;
  updateChecking = true;
  let st;
  try {
    st = await api("/api/update");
  } catch (e) {
    updateChecking = false;
    return; // this build has no updater (e.g. the Python engine)
  }
  updateChecking = false;
  $("#appFoot").hidden = false;
  $("#appVersion").textContent = st.current && st.current !== "dev" ? `Versión ${st.current}` : "Versión de desarrollo";
  const box = $("#updateBox");
  if (st.error) {
    box.hidden = true;
    if (manual) toast(`No se pudo buscar actualizaciones: ${st.error}`, true);
    return;
  }
  if (!st.available) {
    box.hidden = true;
    if (manual) toast(st.reason ? `No se pueden buscar actualizaciones: ${st.reason}.` : `Tienes la última versión (${st.current}).`);
    return;
  }
  box.hidden = false;
  $("#updateTitle").textContent = `Nueva versión ${st.latest} disponible`;
  $("#updateNotes").textContent = st.notes || "Sin notas.";
  $("#updateNotesWrap").hidden = !st.notes;
  $("#updateBtn").hidden = !st.can_apply;
  $("#updateReason").hidden = st.can_apply;
  $("#updateReason").textContent = st.can_apply ? "" : `${st.reason}. ${st.url || ""}`.trim();
}

$("#checkUpdates").addEventListener("click", () => checkUpdates(true));
$("#updateBtn").addEventListener("click", async () => {
  if (isDirty() && !confirm("¿Descartar los cambios sin guardar? La app se reiniciará.")) return;
  const btn = $("#updateBtn");
  btn.disabled = true;
  btn.textContent = "Descargando…";
  try {
    const r = await api("/api/update", { method: "POST" });
    state.t = null; // nothing to keep: avoid the unsaved-changes prompt on close
    btn.textContent = r.restarting ? "Reiniciando…" : "Instalada";
    toast(r.restarting ? `Versión ${r.version} instalada. Reiniciando…` : `Versión ${r.version} instalada. Cierra y abre la app.`);
  } catch (e) {
    btn.disabled = false;
    btn.textContent = "Actualizar y reiniciar";
    toast(e.message, true);
  }
});

/* ---------- tabs ---------- */
function selectTab(name) {
  document.querySelectorAll(".tabs button").forEach((b) => b.setAttribute("aria-selected", String(b.dataset.tab === name)));
  document.querySelectorAll(".tab-panel").forEach((p) => { p.hidden = p.dataset.panel !== name || (!state.t && name !== "files" && name !== "versions"); });
  if (state.t) requestAnimationFrame(() => { drawDyno(); drawGears(); });
}

/* ---------- wiring ---------- */
$("#search").addEventListener("input", renderCarList);
document.querySelectorAll(".tabs button").forEach((b) => b.addEventListener("click", () => selectTab(b.dataset.tab)));
$("#withBoost").addEventListener("change", update);

$("#mult").addEventListener("input", (e) => { state.mult = Number(e.target.value); renderCurveTable(); update(); });
$("#applyTarget").addEventListener("click", () => {
  const target = Number($("#targetHp").value);
  if (!(target > 0)) return toast("Escribe la potencia máxima que quieres, en hp.", true);
  const base = peaks(dynoPoints(state.curveBase, state.t.engine.turbos, $("#withBoost").checked), state.t.engine.limiter).hp.hp;
  if (!base) return toast("La curva no tiene potencia que escalar.", true);
  state.mult = target / base;
  $("#mult").value = state.mult;
  renderCurveTable();
  update();
});
$("#resetCurve").addEventListener("click", () => {
  state.curveBase = clone(state.orig.engine.power_curve);
  state.mult = 1;
  $("#mult").value = 1;
  renderCurveTable();
  update();
});
$("#addPoint").addEventListener("click", () => {
  const last = state.curveBase[state.curveBase.length - 1] || [0, 0];
  state.curveBase.push([last[0] + 250, last[1]]);
  renderCurveTable();
  update();
});

$("#traction").addEventListener("change", (e) => { state.t.drivetrain.traction = e.target.value; update(); });
$("#gearPlus").addEventListener("click", () => {
  const g = state.t.drivetrain.gears;
  if (g.length >= 10) return;
  const lastStep = g.length > 1 ? g[g.length - 1] / g[g.length - 2] : 0.8;
  g.push(round(g[g.length - 1] * lastStep, 3));
  renderGears();
  update();
});
$("#gearMinus").addEventListener("click", () => {
  if (state.t.drivetrain.gears.length > 1) state.t.drivetrain.gears.pop();
  renderGears();
  update();
});

$("#saveBtn").addEventListener("click", save);
$("#discardBtn").addEventListener("click", () => setCar(state.car));
$("#saveFile").addEventListener("click", saveFile);
$("#exportBtn").addEventListener("click", async () => {
  try {
    const r = await api(`/api/cars/${encodeURIComponent(state.carId)}/export`, { method: "POST" });
    toast(`Descomprimido en ${r.folder}`);
  } catch (e) { toast(e.message, true); }
});
document.addEventListener("keydown", (e) => {
  if ((e.ctrlKey || e.metaKey) && e.key === "s") { e.preventDefault(); save(); }
});
window.addEventListener("beforeunload", (e) => { if (isDirty()) e.preventDefault(); });
window.addEventListener("resize", () => { if (state.t) { drawDyno(); drawGears(); } });

loadCars();
checkUpdates();
