/* ============================================================
   设备唤醒插件（WakeGuard）独立前端模块
   完全基于 window.__rpc("plugin.wakeguard.*") 与后端通信，
   不依赖校园网业务字段，可随时独立拆出为单独应用。
   ============================================================ */
(function () {
  "use strict";

  const VIEW_ID = "view-wakeguard";

  const state = {
    loading: false,
    busy: false,
    snapshot: null,
    editingKey: "",
    expanded: new Set(),
    initialized: false,
  };

  function rpc(method, params) {
    return window.__rpc(method, params || {});
  }

  function esc(s) {
    return String(s ?? "").replace(/[&<>"']/g, (c) => ({
      "&": "&amp;",
      "<": "&lt;",
      ">": "&gt;",
      '"': "&quot;",
      "'": "&#39;",
    }[c]));
  }

  function notify(msg, kind) {
    if (typeof window.toast === "function") {
      window.toast(msg, kind || "");
    }
    const live = document.getElementById("wgLive");
    if (live && msg) {
      live.textContent = msg;
    }
  }

  function categoryIcon(cat) {
    switch (cat) {
      case "mouse":
        return '<svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7"><rect x="6" y="3" width="12" height="18" rx="6"/><path d="M12 7v3" stroke-linecap="round"/></svg>';
      case "touchpad":
        return '<svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7"><rect x="3" y="5" width="18" height="14" rx="2.5"/><path d="M3 14.5h18M12 14.5v4.5" stroke-linecap="round"/></svg>';
      case "keyboard":
        return '<svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7"><rect x="3" y="6" width="18" height="12" rx="2.2"/><path d="M7 10h.01M10.5 10h.01M14 10h.01M17 10h.01M7 14h10" stroke-linecap="round"/></svg>';
      default:
        return '<svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7"><circle cx="12" cy="12" r="8"/><path d="M12 8v4l2.5 2.5" stroke-linecap="round"/></svg>';
    }
  }

  function render() {
    const root = document.getElementById(VIEW_ID);
    if (!root) return;

    const snap = state.snapshot;
    if (!snap && state.loading) {
      root.innerHTML =
        '<header class="page-head"><h1>设备唤醒</h1>' +
        '<p class="page-sub">正在扫描本机输入设备与电源唤醒状态…</p></header>' +
        '<div class="wg-empty">正在读取设备管理器中的键盘、鼠标与触控板…</div>';
      return;
    }

    if (!snap) {
      root.innerHTML =
        '<header class="page-head"><h1>设备唤醒</h1>' +
        '<p class="page-sub">管理外设与内置输入设备的唤醒权限，提供息屏防误触护卫</p></header>' +
        '<div class="wg-empty">暂未读取到设备列表，请点击重新扫描。<div style="margin-top:12px">' +
        '<button type="button" class="btn btn-primary btn-sm" id="wgRetry">重新扫描</button></div></div>';
      document.getElementById("wgRetry")?.addEventListener("click", () => refresh(true));
      return;
    }

    if (!snap.supported) {
      root.innerHTML =
        '<header class="page-head"><h1>设备唤醒</h1>' +
        '<p class="page-sub">该模块依赖 Windows 设备管理与电源控制接口。</p></header>' +
        `<div class="wg-empty">${esc(snap.message || "当前系统不支持设备唤醒管理")}</div>`;
      return;
    }

    const devices = snap.devices || [];
    const wakeEnabledNum = snap.wake_enabled_endpoints || 0;
    const wakeCapableNum = snap.wake_capable_endpoints || 0;
    const isSafe = wakeEnabledNum === 0;

    const heroClass = isSafe ? "is-safe" : "is-armed";
    const heroKicker = snap.guard_active
      ? "息屏防误触护卫运行中"
      : isSafe
        ? "夜间睡眠保护 · 电源唤醒已全部关闭"
        : "部分设备允许唤醒休眠计算机";
    const heroTitle = snap.guard_active
      ? "息屏防误触正在守护"
      : isSafe
        ? "电源唤醒已全部静默"
        : `${wakeEnabledNum} 个接口允许唤醒电脑`;
    const heroDesc = snap.guard_active
      ? "已临时静音目标鼠标或触控板并保持显示器熄灭，按下键盘任意实体按键即可恢复。"
      : isSafe
        ? "已检测到的所有支持电源管理的键鼠接口均未勾选「允许此设备唤醒计算机」。如需保持开机仅关屏防鼠标移动点亮，可直接使用下方「息屏防误触」。"
        : "开启了电源唤醒的设备在轻触或移动时会从睡眠唤醒系统；你可以在下方逐一关闭或一键全部禁止。";

    const disabledBanner = (snap.disabled_count > 0 || snap.guard_active)
      ? `<div class="wg-alert" role="status">
           <div class="wg-alert-text">
             <strong>${snap.guard_active ? "息屏防误触护卫运行中" : `检测到 ${snap.disabled_count} 个输入接口处于禁用状态`}</strong>
             <span>若之前意外退出导致鼠标或触控板未恢复，可点击右侧按钮一键恢复。</span>
           </div>
           <button type="button" class="btn btn-ghost btn-sm" id="wgBtnRestore" ${state.busy ? "disabled" : ""}>恢复禁用设备</button>
         </div>`
      : "";

    const cardsHtml = devices.length
      ? devices.map(renderCard).join("")
      : '<div class="wg-empty">未检测到可用的键盘、鼠标或触控板硬件节点。</div>';

    root.innerHTML = `
      <header class="page-head">
        <h1>设备唤醒</h1>
        <p class="page-sub">真实读取本机连接的键盘、鼠标与内置触控板，管理设备管理器「允许此设备唤醒计算机」开关，并支持息屏防误触静音。</p>
      </header>

      <div id="wgLive" class="wg-live" aria-live="polite"></div>

      <section class="wg-hero ${heroClass}" aria-label="唤醒状态摘要">
        <div class="wg-hero-main">
          <div class="wg-hero-kicker"><span class="wg-hero-dot" aria-hidden="true"></span><span>${esc(heroKicker)}</span></div>
          <div class="wg-hero-title">${esc(heroTitle)}</div>
          <p class="wg-hero-desc">${esc(heroDesc)}</p>
        </div>
        <div class="wg-hero-stats">
          <div class="wg-stat">
            <strong>${devices.length}</strong>
            <span>识别硬件</span>
          </div>
          <div class="wg-stat">
            <strong>${wakeEnabledNum}<small style="font-size:11px;font-weight:500;color:var(--tx-3)">/${wakeCapableNum}</small></strong>
            <span>允许唤醒</span>
          </div>
        </div>
      </section>

      ${disabledBanner}

      <div class="wg-toolbar">
        <div class="wg-toolbar-left">
          <button type="button" class="btn btn-primary" id="wgBtnSleepGuard" ${state.busy ? "disabled" : ""}>
            <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><path d="M12 3v6" stroke-linecap="round"/><path d="M7.5 5.4A8.5 8.5 0 1 0 19.6 15.6 7 7 0 0 1 9.4 5.4Z" stroke-linecap="round" stroke-linejoin="round"/></svg>
            <span>息屏防误触</span>
          </button>
          <button type="button" class="btn btn-ghost" id="wgBtnDisableAll" ${state.busy || wakeCapableNum === 0 || wakeEnabledNum === 0 ? "disabled" : ""}>全部禁止唤醒</button>
          <button type="button" class="btn btn-quiet" id="wgBtnEnableAll" ${state.busy || wakeCapableNum === 0 || wakeEnabledNum === wakeCapableNum ? "disabled" : ""}>全部允许唤醒</button>
        </div>
        <div class="wg-toolbar-right">
          <span class="wg-perm-pill ${snap.elevated ? "elevated" : ""}">${snap.elevated ? "已获管理员权限" : "修改时将请求授权"}</span>
          <button type="button" class="btn btn-quiet btn-sm" id="wgBtnScan" ${state.busy || state.loading ? "disabled" : ""}>重新扫描</button>
        </div>
      </div>

      <div class="wg-list">${cardsHtml}</div>

      <p class="wg-foot-note">
        提示：自定义名称与「息屏静音」偏好独立保存在插件配置 <code>wakeguard.json</code> 中，按硬件 VID/PID 与设备标识记忆；
        按电源键进入真正睡眠需通过「允许唤醒」控制，保持电脑开机仅关闭屏幕需使用「息屏防误触」。
      </p>

      <dialog class="wg-dialog" id="wgGuardDialog" aria-labelledby="wgDialogTitle">
        <div class="modal-icon" aria-hidden="true">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><path d="M12 3v6" stroke-linecap="round"/><path d="M7.5 5.4A8.5 8.5 0 1 0 19.6 15.6 7 7 0 0 1 9.4 5.4Z" stroke-linecap="round" stroke-linejoin="round"/></svg>
        </div>
        <h2 class="modal-title" id="wgDialogTitle">开启息屏防误触？</h2>
        <p class="modal-body" style="margin-bottom:14px">确认后将在 3 秒后关闭显示器，并临时静音以下已标记设备的移动输入（无黑窗后台守护）；随时按键盘任意物理按键即可点亮屏幕并自动恢复。</p>
        <div class="wg-dialog-targets" id="wgDialogTargets"></div>
        <label class="wg-dialog-opt" for="wgOptAlsoWake">
          <div>
            <strong>同时关闭所有设备的「允许唤醒计算机」</strong>
            <span>避免后续进入系统睡眠时被键盘或鼠标重新唤醒</span>
          </div>
          <input type="checkbox" switch role="switch" class="wg-switch" id="wgOptAlsoWake" ${snap.guard_also_disable_wake ? "checked" : ""} aria-checked="${snap.guard_also_disable_wake ? "true" : "false"}">
        </label>
        <div class="modal-actions">
          <button type="button" class="btn btn-ghost" id="wgDialogCancel">取消</button>
          <button type="button" class="btn btn-primary" id="wgDialogConfirm">立即开始 (3 秒后息屏)</button>
        </div>
      </dialog>
    `;

    bindEvents(root, snap);
  }

  function renderCard(dev) {
    const isEditing = state.editingKey === dev.stable_key;
    const isExpanded = state.expanded.has(dev.stable_key);
    const hasCustom = !!dev.custom_name;
    const eps = dev.endpoints || [];

    const rolesHtml = (dev.roles || [])
      .map((r) => `<span class="wg-tag ${esc(dev.transport)}">${esc(r)}</span>`)
      .join("");

    const disabledBadge = dev.has_disabled_endpoint
      ? '<span class="wg-tag warn">含已禁用接口</span>'
      : "";

    const titleSection = isEditing
      ? `<form class="wg-rename-form" data-rename-form="${esc(dev.stable_key)}">
           <input type="text" class="wg-rename-input" maxlength="32"
                  value="${esc(dev.custom_name || dev.hardware_name)}"
                  placeholder="留空恢复默认硬件名"
                  aria-label="编辑 ${esc(dev.display_name)} 自定义名称">
           <button type="submit" class="btn btn-primary btn-sm">保存</button>
           <button type="button" class="btn btn-quiet btn-sm" data-rename-cancel>取消</button>
         </form>`
      : `<div class="wg-title-row">
           <span class="wg-name">${esc(dev.display_name)}</span>
           ${hasCustom ? `<span class="wg-raw-name">(${esc(dev.hardware_name)})</span>` : ""}
           <button type="button" class="wg-rename-btn"
                   data-rename-start="${esc(dev.stable_key)}"
                   aria-label="重命名 ${esc(dev.display_name)}"
                   title="自定义设备名称">
             <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><path d="m14.5 5.5 4 4M4 20l4.5-1 10-10a2.8 2.8 0 0 0-4-4l-10 10L4 20Z" stroke-linecap="round" stroke-linejoin="round"/></svg>
           </button>
         </div>`;

    const wakeControl = dev.wake_supported
      ? `<label class="wg-switch-wrap">
           <span class="wg-switch-label">允许唤醒</span>
           <input type="checkbox" switch role="switch" class="wg-switch"
                  data-wake-group="${esc(dev.stable_key)}"
                  aria-label="允许 ${esc(dev.display_name)} 唤醒计算机"
                  aria-checked="${dev.wake_enabled ? "true" : "false"}"
                  ${dev.wake_enabled ? "checked" : ""}
                  ${state.busy ? "disabled" : ""}>
         </label>`
      : '<span class="wg-unsupported" title="该设备未在 Windows 电源管理中开放唤醒接口">系统未开放唤醒</span>';

    const wakeSummary = dev.wake_supported
      ? `${dev.wake_enabled_count}/${dev.wake_total_count} 个接口允许唤醒 · 共 ${eps.length} 个底层接口`
      : `共检测到 ${eps.length} 个底层接口（不支持电源唤醒管理）`;

    const epListId = "wg-eps-" + dev.stable_key.replace(/[^a-zA-Z0-9_-]/g, "_");
    const epRows = eps.map((ep) => {
      const epControl = ep.wake_supported
        ? `<input type="checkbox" switch role="switch" class="wg-switch"
                  data-wake-ep="${esc(ep.instance_id)}"
                  aria-label="允许接口 ${esc(ep.name)} 唤醒计算机"
                  aria-checked="${ep.wake_enabled ? "true" : "false"}"
                  ${ep.wake_enabled ? "checked" : ""}
                  ${state.busy ? "disabled" : ""}>`
        : '<span class="wg-unsupported">不支持唤醒</span>';

      return `
        <div class="wg-ep-row">
          <div class="wg-ep-info">
            <div class="wg-ep-name">
              <span>${esc(ep.name)}</span>
              <span class="wg-ep-class">${esc(ep.class)}</span>
              ${ep.disabled ? '<span class="wg-tag warn">已禁用</span>' : ""}
            </div>
            <div class="wg-ep-id">${esc(ep.instance_id)}</div>
          </div>
          ${epControl}
        </div>`;
    }).join("");

    return `
      <article class="wg-card" data-device-key="${esc(dev.stable_key)}">
        <div class="wg-card-top">
          <div class="wg-card-id">
            <div class="wg-icon ${esc(dev.category)}">${categoryIcon(dev.category)}</div>
            <div class="wg-info">
              ${titleSection}
              <div class="wg-meta">
                ${rolesHtml}
                <span class="wg-tag">${esc(dev.transport_label)}</span>
                <span class="wg-tag code">${esc(dev.hardware_code)}</span>
                ${disabledBadge}
              </div>
            </div>
          </div>
          <div class="wg-controls">
            <button type="button" class="wg-guard-chip"
                    data-guard-toggle="${esc(dev.stable_key)}"
                    data-guard-next="${dev.guard_disable ? "false" : "true"}"
                    aria-pressed="${dev.guard_disable ? "true" : "false"}"
                    aria-label="在息屏防误触时静音 ${esc(dev.display_name)}"
                    title="点击切换：选中后启动「息屏防误触」时将临时静音该设备，按键盘任意键恢复"
                    ${state.busy ? "disabled" : ""}>
              ${dev.guard_disable
                ? '<svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9"><path d="M12 3.5 19 6v5.5c0 4.6-3 7.6-7 9-4-1.4-7-4.4-7-9V6l7-2.5Z" stroke-linejoin="round"/><path d="m9 12 2.2 2.2L15.5 10" stroke-linecap="round" stroke-linejoin="round"/></svg>'
                : '<svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><circle cx="12" cy="12" r="8"/></svg>'}
              <span>${dev.guard_disable ? "息屏静音" : "息屏保留"}</span>
            </button>
            ${wakeControl}
          </div>
        </div>

        <div class="wg-card-foot">
          <span class="wg-wake-summary">${esc(wakeSummary)}</span>
          <button type="button" class="wg-expand-btn"
                  data-expand="${esc(dev.stable_key)}"
                  aria-expanded="${isExpanded ? "true" : "false"}"
                  aria-controls="${esc(epListId)}">
            <span>${isExpanded ? "收起底层接口" : `查看 ${eps.length} 个设备接口`}</span>
            <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><path d="m6 9 6 6 6-6" stroke-linecap="round" stroke-linejoin="round"/></svg>
          </button>
        </div>

        <div class="wg-endpoints" id="${esc(epListId)}" ${isExpanded ? "" : "hidden"}>
          ${epRows}
        </div>
      </article>
    `;
  }

  function bindEvents(root, snap) {
    root.querySelector("#wgBtnScan")?.addEventListener("click", () => refresh(true));
    root.querySelector("#wgBtnRestore")?.addEventListener("click", handleRestore);
    root.querySelector("#wgBtnDisableAll")?.addEventListener("click", () => handleSetAllWake(false));
    root.querySelector("#wgBtnEnableAll")?.addEventListener("click", () => handleSetAllWake(true));
    root.querySelector("#wgBtnSleepGuard")?.addEventListener("click", () => openGuardDialog(snap));

    // 物理设备分组唤醒总开关
    root.querySelectorAll("[data-wake-group]").forEach((el) => {
      el.addEventListener("change", async (e) => {
        const key = e.currentTarget.dataset.wakeGroup;
        const enable = !!e.currentTarget.checked;
        e.currentTarget.setAttribute("aria-checked", enable ? "true" : "false");
        const dev = (state.snapshot?.devices || []).find((d) => d.stable_key === key);
        if (!dev) return;
        const ids = (dev.endpoints || []).filter((ep) => ep.wake_supported).map((ep) => ep.instance_id);
        await applyWakeChange(ids, enable, e.currentTarget);
      });
    });

    // 单个底层接口唤醒开关
    root.querySelectorAll("[data-wake-ep]").forEach((el) => {
      el.addEventListener("change", async (e) => {
        const id = e.currentTarget.dataset.wakeEp;
        const enable = !!e.currentTarget.checked;
        e.currentTarget.setAttribute("aria-checked", enable ? "true" : "false");
        await applyWakeChange([id], enable, e.currentTarget);
      });
    });

    // 息屏静音偏好切换
    root.querySelectorAll("[data-guard-toggle]").forEach((btn) => {
      btn.addEventListener("click", async (e) => {
        const key = e.currentTarget.dataset.guardToggle;
        const next = e.currentTarget.dataset.guardNext === "true";
        state.busy = true;
        render();
        try {
          const r = await rpc("plugin.wakeguard.set_guard_pref", {
            stable_key: key,
            guard_disable: next,
          });
          if (r.snapshot) state.snapshot = r.snapshot;
          if (!r.ok) throw new Error(r.error || "保存偏好失败");
          notify(next ? "已加入息屏静音清单" : "已设为息屏保持可用", "ok");
        } catch (err) {
          notify(err.message, "err");
        } finally {
          state.busy = false;
          render();
        }
      });
    });

    // 展开/收起底层接口
    root.querySelectorAll("[data-expand]").forEach((btn) => {
      btn.addEventListener("click", (e) => {
        const key = e.currentTarget.dataset.expand;
        if (state.expanded.has(key)) state.expanded.delete(key);
        else state.expanded.add(key);
        render();
      });
    });

    // 就地重命名
    root.querySelectorAll("[data-rename-start]").forEach((btn) => {
      btn.addEventListener("click", (e) => {
        state.editingKey = e.currentTarget.dataset.renameStart;
        render();
        const inp = root.querySelector(".wg-rename-input");
        if (inp) {
          inp.focus();
          inp.select();
        }
      });
    });

    const form = root.querySelector("[data-rename-form]");
    if (form) {
      form.addEventListener("submit", async (e) => {
        e.preventDefault();
        const key = form.dataset.renameForm;
        const inp = form.querySelector(".wg-rename-input");
        const alias = (inp ? inp.value : "").trim();
        await saveAlias(key, alias);
      });
      form.querySelector("[data-rename-cancel]")?.addEventListener("click", () => {
        state.editingKey = "";
        render();
      });
      form.querySelector(".wg-rename-input")?.addEventListener("keydown", (e) => {
        if (e.key === "Escape") {
          e.preventDefault();
          state.editingKey = "";
          render();
        }
      });
    }
  }

  async function saveAlias(stableKey, alias) {
    state.busy = true;
    render();
    try {
      const r = await rpc("plugin.wakeguard.set_alias", {
        stable_key: stableKey,
        alias: alias,
      });
      if (!r.ok) throw new Error(r.error || "保存名称失败");
      if (r.snapshot) state.snapshot = r.snapshot;
      state.editingKey = "";
      notify(alias ? `已重命名为「${alias}」` : "已恢复硬件默认名称", "ok");
    } catch (err) {
      notify(err.message, "err");
    } finally {
      state.busy = false;
      render();
    }
  }

  async function applyWakeChange(instanceIDs, enable, switchEl) {
    if (!instanceIDs.length) return;
    state.busy = true;
    render();
    try {
      const r = await rpc("plugin.wakeguard.set_wake", {
        instance_ids: instanceIDs,
        enable: enable,
      });
      if (r.snapshot) state.snapshot = r.snapshot;
      if (!r.ok) throw new Error(r.error || "修改电源唤醒失败");
      notify(enable ? "已允许设备唤醒计算机" : "已禁止设备唤醒计算机", "ok");
    } catch (err) {
      if (switchEl) {
        switchEl.checked = !enable;
        switchEl.setAttribute("aria-checked", !enable ? "true" : "false");
      }
      notify(err.message, "err");
    } finally {
      state.busy = false;
      render();
    }
  }

  async function handleSetAllWake(enable) {
    const devices = state.snapshot?.devices || [];
    const ids = [];
    devices.forEach((d) => {
      (d.endpoints || []).forEach((ep) => {
        if (ep.wake_supported && ep.wake_enabled !== enable) {
          ids.push(ep.instance_id);
        }
      });
    });
    if (!ids.length) {
      notify(enable ? "所有支持唤醒的接口已处于开启状态" : "所有设备均已关闭唤醒", "ok");
      return;
    }
    await applyWakeChange(ids, enable, null);
  }

  async function handleRestore() {
    state.busy = true;
    render();
    try {
      const r = await rpc("plugin.wakeguard.restore_disabled");
      if (r.snapshot) state.snapshot = r.snapshot;
      if (!r.ok) throw new Error(r.error || "恢复设备失败");
      notify(r.restored ? `已恢复 ${r.restored} 个输入接口` : "当前没有需要恢复的禁用接口", "ok");
    } catch (err) {
      notify(err.message, "err");
    } finally {
      state.busy = false;
      render();
    }
  }

  function openGuardDialog(snap) {
    const dlg = document.getElementById("wgGuardDialog");
    if (!dlg) return;

    const targets = (snap.devices || []).filter((d) => d.guard_disable);
    const box = document.getElementById("wgDialogTargets");
    if (box) {
      if (targets.length) {
        box.innerHTML =
          "<strong>息屏期间将临时静音的设备：</strong><ul>" +
          targets.map((t) => `<li>${esc(t.display_name)}</li>`).join("") +
          "</ul>";
      } else {
        box.innerHTML = "<strong>未勾选任何静音设备：</strong>仅在 3 秒后关闭显示器，不会禁用鼠标或触控板。";
      }
    }

    const optWake = document.getElementById("wgOptAlsoWake");
    if (optWake) {
      optWake.checked = !!snap.guard_also_disable_wake;
      optWake.setAttribute("aria-checked", optWake.checked ? "true" : "false");
      optWake.onchange = () => {
        optWake.setAttribute("aria-checked", optWake.checked ? "true" : "false");
      };
    }

    const btnCancel = document.getElementById("wgDialogCancel");
    const btnConfirm = document.getElementById("wgDialogConfirm");
    if (btnCancel) btnCancel.onclick = () => dlg.close();
    if (btnConfirm) {
      btnConfirm.onclick = async () => {
        const alsoWake = optWake ? !!optWake.checked : true;
        dlg.close();
        await startSleepGuard(alsoWake);
      };
    }

    dlg.showModal();
  }

  async function startSleepGuard(alsoWake) {
    state.busy = true;
    render();
    try {
      const r = await rpc("plugin.wakeguard.sleep_guard", {
        also_disable_wake: alsoWake,
        disable_pointers: true,
        delay_sec: 3,
      });
      if (r.snapshot) state.snapshot = r.snapshot;
      if (!r.ok) throw new Error(r.error || "启动息屏防误触失败");
      notify("息屏防误触已启动，3 秒后关闭屏幕（按任意实体键盘按键恢复）", "ok");
    } catch (err) {
      notify(err.message, "err");
    } finally {
      state.busy = false;
      render();
    }
  }

  async function refresh(showToast) {
    if (state.loading) return;
    state.loading = true;
    if (!state.snapshot) render();
    try {
      const snap = await rpc("plugin.wakeguard.scan");
      state.snapshot = snap;
      state.initialized = true;
      if (showToast) notify(`已扫描到 ${(snap.devices || []).length} 个输入硬件`, "ok");
    } catch (err) {
      notify(err.message, "err");
    } finally {
      state.loading = false;
      const dlg = document.getElementById("wgGuardDialog");
      if (!state.editingKey && !(dlg && dlg.open)) {
        render();
      }
    }
  }

  window.WakeGuardPlugin = {
    onActivate() {
      if (state.snapshot) render();
      refresh(false);
    },
    onForeground() {
      const dlg = document.getElementById("wgGuardDialog");
      if (state.editingKey || (dlg && dlg.open)) return;
      refresh(false);
    },
  };
})();
