import { cleanupPopoversWithin } from "./popover.js";
import {
    createReleaseAnnouncementState,
    parseReleaseVersion,
    shouldAnnounceRelease,
} from "./release-announcement-state.js";
import { frontendDiagnosticError } from "./diagnostics.js";

export function setupReleaseAnnouncement() {
    const dialog = document.getElementById("release-announcement");
    if (!dialog || dialog.dataset.initialized === "true") return;
    dialog.dataset.initialized = "true";

    const version = dialog.dataset.version;
    const notesAvailable = dialog.dataset.notesAvailable === "true";
    const errorMessage = dialog.querySelector("[data-release-announcement-error]");
    const desktopTrigger = document.querySelector(".dashboard-switcher");
    const mobileToggle = document.querySelector(".mobile-navigation-page-links-input");
    const acknowledge = dialog.querySelector("[data-release-announcement-acknowledge]");
    const fullLink = dialog.querySelector("[data-release-announcement-full-link]");
    if (parseReleaseVersion(version)) {
        fullLink.href = `https://github.com/samcro1967/glance/releases/tag/${encodeURIComponent(version)}`;
        fullLink.hidden = false;
    }
    let storageFailed = false;
    let openedManually = false;
    let returnFocus = null;

    const state = createReleaseAnnouncementState(pageData, () => {
        storageFailed = true;
        errorMessage.hidden = false;
    });

    function open(trigger = null) {
        if (dialog.open) return;
        returnFocus = trigger || document.activeElement;
        if (desktopTrigger) cleanupPopoversWithin(desktopTrigger);
        if (mobileToggle) mobileToggle.checked = false;
        dialog.showModal();
    }

    document.querySelectorAll("[data-release-announcement-open]").forEach(trigger => {
        trigger.addEventListener("click", () => {
            openedManually = true;
            const focusTarget = desktopTrigger?.contains(trigger) ||
                trigger.closest("#glance-popover") ? desktopTrigger :
                trigger.closest(".mobile-navigation") ? mobileToggle : trigger;
            open(focusTarget);
        });
    });

    acknowledge?.addEventListener("click", async () => {
        acknowledge.disabled = true;
        errorMessage.hidden = true;
        try {
            if (await state.acknowledge(version)) dialog.close();
            else errorMessage.hidden = false;
        } catch (error) {
            errorMessage.hidden = false;
            frontendDiagnosticError("release_announcement_save_error", error);
        } finally {
            acknowledge.disabled = false;
        }
    });

    dialog.addEventListener("close", () => {
        // A queued close event from the previous opening must not clear
        // the new focus target if the dialog has already been reopened.
        if (dialog.open) return;
        returnFocus?.focus({ preventScroll: true });
        returnFocus = null;
    });

    if (!notesAvailable || !parseReleaseVersion(version)) return;

    void state.load().then(acknowledged => {
        if (!storageFailed && !openedManually &&
            shouldAnnounceRelease(version, acknowledged, notesAvailable)) {
            const projectDialog = document.querySelector("#project-announcements[open]");
            if (projectDialog) {
                projectDialog.addEventListener("close", () => {
                    if (!openedManually && !storageFailed && !document.querySelector("dialog[open]")) open();
                }, { once: true });
            } else open();
        }
    }).catch(error => {
        frontendDiagnosticError("release_announcement_load_error", error);
    });
}
