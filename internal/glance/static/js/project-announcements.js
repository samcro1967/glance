import { cleanupPopoversWithin } from "./popover.js";
import { createProjectAnnouncementState, projectDisplayLimit, validProjectID } from "./project-announcement-state.js";

export function setupProjectAnnouncements(data) {
    const dialog = document.getElementById("project-announcements");
    if (!dialog) return;

    const triggers = [...document.querySelectorAll("[data-project-announcements-open]")];
    const dots = [...document.querySelectorAll("[data-project-announcement-dot]")];
    const desktop = document.querySelector(".dashboard-switcher");
    const mobile = document.querySelector(".mobile-navigation-page-links-input");
    const header = dialog.querySelector("h2");
    const status = dialog.querySelector("[data-project-announcements-status]");
    const list = dialog.querySelector("[data-project-announcements-items]");
    const error = dialog.querySelector("[data-project-announcements-error]");
    const markAll = dialog.querySelector("[data-project-announcements-all]");
    const surfaces = [...triggers, desktop, mobile].filter(Boolean);
    const formatDate = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" });
    let items = [];
    let read = new Set();
    let statusName = "loading";
    let state, server, readKnown, returnFocus, refreshTimer, expiryTimer;
    let pending = false, queued, writing = false, disabled = false;
    let stateError = "", saveError = "";

    function render() {
        const active = document.activeElement;
        const focusedID = active?.dataset.projectRead;
        const focusedLink = active?.dataset.projectLink;
        const unread = readKnown ? items.filter(item => !read.has(item.id)) : [];
        const hasUnread = !disabled && unread.length > 0;
        for (const dot of dots) dot.hidden = !hasUnread;
        for (const node of surfaces) {
            if (hasUnread) node.setAttribute("aria-description", "Unread announcements");
            else node.removeAttribute("aria-description");
        }
        for (const trigger of triggers) trigger.hidden = disabled;
        if (disabled && dialog.open) dialog.close();
        if (!dialog.open) return;

        const messages = {
            loading: "Loading announcements…",
            unavailable: "Announcements are temporarily unavailable.",
            ready: "No announcements to display.",
        };
        status.textContent = messages[statusName];
        status.hidden = items.length > 0;
        list.hidden = items.length === 0;
        markAll.hidden = unread.length === 0;
        markAll.disabled = writing;
        error.textContent = saveError || stateError;
        error.hidden = !error.textContent;

        list.replaceChildren(...items.map(item => {
            const row = document.createElement("li");
            const details = document.createElement("div");
            const timestamp = document.createElement("time");
            timestamp.dateTime = item.published;
            timestamp.textContent = formatDate.format(new Date(item.published));
            const title = document.createElement("p");
            title.textContent = item.title;
            const link = document.createElement("a");
            link.href = item.url;
            link.target = "_blank";
            link.rel = "noopener noreferrer";
            link.textContent = "View announcement";
            link.dataset.projectLink = item.id;
            link.setAttribute("aria-label", `View announcement: ${item.title}`);
            details.append(timestamp, title, link);
            row.append(details);
            const isUnread = readKnown && !read.has(item.id);
            row.dataset.unread = String(isUnread);
            if (isUnread) {
                const button = document.createElement("button");
                button.type = "button";
                button.className = "release-announcement-close";
                button.textContent = "Mark as read";
                button.dataset.projectRead = item.id;
                button.setAttribute("aria-label", `Mark as read: ${item.title}`);
                button.disabled = writing;
                row.append(button);
            } else {
                const label = document.createElement("span");
                label.className = "color-text-subdue";
                label.textContent = readKnown ? "Read" : "Read status unavailable";
                row.append(label);
            }
            return row;
        }));
        if (focusedID || focusedLink) {
            const item = [...list.querySelectorAll("[data-project-read], [data-project-link]")].find(node =>
                focusedID ? node.dataset.projectRead === focusedID && !node.disabled : node.dataset.projectLink === focusedLink);
            (item ?? header).focus({ preventScroll: true });
        } else if (active === markAll && (markAll.disabled || markAll.hidden)) {
            header.focus({ preventScroll: true });
        }
    }

    async function refresh(force = false) {
        if (disabled && !force) return;
        if (pending || writing) {
            queued = Boolean(queued || force);
            return;
        }
        pending = true;
        try {
            const response = await fetch(`${data.baseURL}/api/project-announcements`, {
                credentials: "same-origin", cache: "no-store", signal: AbortSignal.timeout(8000),
            });
            if ([401, 403, 404].includes(response.status)) {
                disabled = true;
                items = [];
                clearTimeout(expiryTimer);
                clearInterval(refreshTimer);
                refreshTimer = undefined;
                return;
            }
            if (!response.ok) throw new Error("Announcement metadata unavailable");
            const result = await response.json();
            if (result.scope !== data.searchHistoryScope) {
                disabled = true;
                items = [];
                clearTimeout(expiryTimer);
                clearInterval(refreshTimer);
                refreshTimer = undefined;
                return;
            }
            const unchanged = statusName === result.status &&
                JSON.stringify(items) === JSON.stringify(result.items);
            disabled = false;
            startFallback();
            if (!["loading", "unavailable", "ready"].includes(result.status) || !Array.isArray(result.items) ||
                result.items.length > projectDisplayLimit || result.items.some(item =>
                    !validProjectID(item.id) || typeof item.title !== "string" || !Number.isFinite(Date.parse(item.published)) ||
                    item.url !== `https://github.com/samcro1967/glance/wiki/${item.id}`)) throw new Error("Invalid announcement data");
            statusName = result.status;
            if (!unchanged) items = result.items;
            clearTimeout(expiryTimer);
            if (statusName === "ready") {
                expiryTimer = setTimeout(() => {
                    items = [];
                    statusName = "unavailable";
                    render();
                    void refresh();
                }, Math.max(0, Math.min(172800000, result.maxAgeMs)));
            }
            if (server !== result.server || !state) {
                readKnown = false;
                read.clear();
                server = result.server;
                state = createProjectAnnouncementState(data, server);
            }
            try {
                for (const id of await state.load()) read.add(id);
                readKnown = true;
                stateError = "";
            } catch {
                stateError = "Read status could not be loaded.";
            }
        } catch {
            if (statusName === "loading") statusName = "unavailable";
            if (!readKnown && statusName === "ready") stateError = "Read status could not be loaded.";
        } finally {
            pending = false;
            render();
            if (queued !== undefined) {
                const force = queued;
                queued = undefined;
                void refresh(force);
            }
        }
    }

    async function acknowledge(ids) {
        if (disabled || !readKnown || writing || !ids.length) return;
        writing = true;
        saveError = "";
        render();
        try {
            for (const id of await state.acknowledge(ids)) read.add(id);
        } catch {
            saveError = "Read status could not be saved. Try again.";
        } finally {
            writing = false;
            render();
            void refresh();
        }
    }

    function startFallback() {
        refreshTimer ??= setInterval(() => {
            if (!document.hidden) void refresh();
        }, 60_000);
    }

    for (const trigger of triggers) {
        trigger.addEventListener("click", () => {
            if (disabled || document.querySelector("dialog[open]")) return;
            returnFocus = desktop?.contains(trigger) || trigger.closest("#glance-popover") ? desktop :
                trigger.closest(".mobile-navigation") ? mobile : trigger;
            if (desktop) cleanupPopoversWithin(desktop);
            if (mobile) mobile.checked = false;
            dialog.showModal();
            render();
            void refresh();
        });
    }
    desktop?.addEventListener("click", () => void refresh());
    desktop?.addEventListener("keydown", event => {
        if (event.key === "Enter" || event.key === " ") void refresh();
    });
    mobile?.addEventListener("change", () => { if (mobile.checked) void refresh(); });
    list.addEventListener("click", event => {
        const id = event.target.closest("[data-project-read]")?.dataset.projectRead;
        if (id && items.some(item => item.id === id)) void acknowledge([id]);
    });
    markAll.addEventListener("click", () => void acknowledge(items.filter(item => !read.has(item.id)).map(item => item.id)));
    dialog.addEventListener("close", () => {
        if (dialog.open) return;
        returnFocus?.focus({ preventScroll: true });
        returnFocus = null;
    });
    document.addEventListener("visibilitychange", () => { if (!document.hidden) void refresh(); });
    window.addEventListener("pagehide", () => {
        clearInterval(refreshTimer);
        refreshTimer = undefined;
        clearTimeout(expiryTimer);
    });
    window.addEventListener("pageshow", event => { if (event.persisted) void refresh(true); });
    startFallback();
    void refresh();
    return () => void refresh(true);
}
