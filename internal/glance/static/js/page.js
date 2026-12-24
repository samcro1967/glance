import { setupReleaseAnnouncement } from "./release-announcement.js";
import { setupProjectAnnouncements } from "./project-announcements.js";
import { createPageReadiness, runPageEnhancements } from "./page-readiness.js";
import { fetchHTMLContent } from "./content-fetch.js";
import { createContentQueue, createContentScopes, slotPriority } from "./progressive-content.js";
import { reconcileLoadingWidgets } from "./widget-loading.js";
import { setupPresentation } from './presentation.js';
import { setupDecorations } from './decorations.js';
import { cleanupPopoversWithin, setupPopovers } from './popover.js';
import { setupMasonries } from './masonry.js';
import { throttledDebounce, isElementVisible, openURLInNewTab } from './utils.js';

import { attachExpandToggleButton, setupCollapsibleList } from './collapsible-list.js';
import { setupSearchBoxes } from './search.js';
import setupImageExpander from './image-expand.js';
import setupWidgetExpander from './widget-expand.js';
import { updateRelativeTimeForElements, setupDynamicRelativeTime } from './relative-time.js';
import { setupClocks, setupFooterMicroClocks, setupAnalogClocks } from './clocks.js';
import { initThemePicker } from './theme.js';
import { setupTrivia } from './trivia.js';

import {
    captureFrontendPerformanceSnapshot,
    frontendDiagnosticLongTaskCapture,
    frontendDiagnostic,
    frontendDiagnosticError,
    runFrontendDiagnosticAsyncStage,
    runFrontendDiagnosticStage
} from "./diagnostics.js";

const CONFIG_EDITOR_AVAILABILITY_TIMEOUT_MS = 5000;

function fetchPageContent(pageData, signal) {
    return fetchHTMLContent(`${pageData.baseURL}/api/pages/${pageData.slug}/layout/`, {
        signal,
        report: (event, fields) => frontendDiagnostic(`page_content_fetch_${event}`, fields),
    });
}

function setupWidgetExpanders(root = document) {
    const triggers = root.querySelectorAll("[data-widget-expand]");
    const cleanupCallbacks = [];

    for (const trigger of triggers) {
        const widgetElement = trigger.closest("[data-widget-id]");
        if (widgetElement === null) continue;

        cleanupCallbacks.push(setupWidgetExpander(
            trigger,
            widgetElement,
            pageData.baseURL,
            initializeExpandedContentRoot
        ));
    }

    return cleanupCallbacks;
}

function setupImageExpanders(root = document) {
    const triggers = root.querySelectorAll("[data-image-expand]");
    const cleanupCallbacks = [];

    for (const trigger of triggers) {
        const cleanup = setupImageExpander(trigger);

        if (root === document) {
            registerLiveWidgetCleanup(
                trigger.closest("[data-widget-id]"),
                cleanup
            );
        } else {
            cleanupCallbacks.push(cleanup);
        }
    }

    return cleanupCallbacks;
}

function setupCarousels(root = document) {
    const carouselElements = root.querySelectorAll(".carousel-container");
    const cleanupCallbacks = [];

    if (carouselElements.length == 0) {
        return cleanupCallbacks;
    }

    for (let i = 0; i < carouselElements.length; i++) {
        const carousel = carouselElements[i];
        carousel.classList.add("show-right-cutoff");
        const itemsContainer = carousel.getElementsByClassName("carousel-items-container")[0];

        const determineSideCutoffs = () => {
            if (itemsContainer.scrollLeft != 0) {
                carousel.classList.add("show-left-cutoff");
            } else {
                carousel.classList.remove("show-left-cutoff");
            }

            if (Math.ceil(itemsContainer.scrollLeft) + itemsContainer.clientWidth < itemsContainer.scrollWidth) {
                carousel.classList.add("show-right-cutoff");
            } else {
                carousel.classList.remove("show-right-cutoff");
            }
        }

        const determineSideCutoffsRateLimited = throttledDebounce(determineSideCutoffs, 20, 100);

        itemsContainer.addEventListener("scroll", determineSideCutoffsRateLimited);
        window.addEventListener("resize", determineSideCutoffsRateLimited);

        const cleanup = () => {
            itemsContainer.removeEventListener("scroll", determineSideCutoffsRateLimited);
            window.removeEventListener("resize", determineSideCutoffsRateLimited);
        };

        if (root === document) {
            registerLiveWidgetCleanup(
                carousel.closest("[data-widget-id]"),
                cleanup
            );
            afterContentReady(determineSideCutoffs);
        } else {
            cleanupCallbacks.push(cleanup);
            determineSideCutoffs();
        }
    }

    return cleanupCallbacks;
}

const STATUS_BAR_TICKER_PIXELS_PER_SECOND = {
    slow: 30,
    normal: 45,
    fast: 70,
};

function setupStatusBarTickers(root = document) {
    const cleanupCallbacks = [];
    const statusBars = root.querySelectorAll(".status-bar-mode-ticker");

    for (const statusBar of statusBars) {
        if (statusBar.dataset.tickerInitialized === "true") {
            continue;
        }

        const track = statusBar.querySelector(".status-bar-track");
        const items = statusBar.querySelector(".status-bar-items:not(.status-bar-items-duplicate)");

        if (track == null || items == null) {
            continue;
        }

        const speed = statusBar.dataset.tickerSpeed;
        const pixelsPerSecond = STATUS_BAR_TICKER_PIXELS_PER_SECOND[speed]
            || STATUS_BAR_TICKER_PIXELS_PER_SECOND.normal;

        const updateTickerGeometry = () => {
            const contentWidth = items.getBoundingClientRect().width;
            const containerWidth = statusBar.getBoundingClientRect().width;

            if (contentWidth <= 0 || containerWidth <= 0) {
                statusBar.dataset.tickerReady = "false";
                return;
            }

            const short = contentWidth < containerWidth;
            const distance = short
                ? containerWidth + contentWidth
                : contentWidth;

            track.style.setProperty(
                "--status-bar-ticker-content-width",
                `${contentWidth}px`
            );
            track.style.setProperty(
                "--status-bar-ticker-container-width",
                `${containerWidth}px`
            );
            track.style.setProperty(
                "--status-bar-ticker-duration",
                `${distance / pixelsPerSecond}s`
            );

            statusBar.dataset.tickerShort = short ? "true" : "false";
            statusBar.dataset.tickerReady = "true";
        };

        updateTickerGeometry();

        if (typeof ResizeObserver !== "undefined") {
            const resizeObserver = new ResizeObserver(updateTickerGeometry);
            resizeObserver.observe(items);
            resizeObserver.observe(statusBar);
            cleanupCallbacks.push(() => resizeObserver.disconnect());
        }

        const handlePointerUp = (event) => {
            if (event.pointerType !== "mouse") {
                return;
            }

            const link = event.target.closest("a");
            if (link != null) {
                link.blur();
            }
        };

        statusBar.addEventListener("pointerup", handlePointerUp);
        cleanupCallbacks.push(() => {
            statusBar.removeEventListener("pointerup", handlePointerUp);
        });

        statusBar.dataset.tickerInitialized = "true";
    }

    return cleanupCallbacks;
}

function syncGroupCriticalStates() {
    const groups = document.getElementsByClassName("widget-type-group");

    for (let g = groups.length - 1; g >= 0; g--) {
        const group = groups[g];
        const content = group.querySelector(":scope > .widget-content");
        if (content === null) {
            continue;
        }

        const header = content.querySelector(
            ":scope > .widget-group-header > .widget-header"
        );
        const contents = content.querySelector(
            ":scope > .widget-group-contents"
        );

        if (header === null || contents === null) {
            continue;
        }

        const titles = header.querySelectorAll(
            ":scope > .widget-group-tab-item > .widget-group-title"
        );
        const tabs = contents.children;
        let groupCritical = false;

        for (let t = 0; t < titles.length; t++) {
            const tab = tabs[t];
            // Group headers survive child replacements. Keep their existing
            // expansion handlers, enabling the control when loading finishes.
            const expandButton = titles[t].parentElement.querySelector("[data-widget-expand]");
            if (expandButton !== null) {
                expandButton.disabled = tab === undefined ||
                    tab.querySelector(':scope > [data-widget-state="loading"]') !== null;
            }
            const critical =
                tab !== undefined &&
                tab.querySelector(
                    ":scope > .widget[data-widget-status=critical], :scope > .widget.widget-group-critical"
                ) !== null;

            titles[t].classList.toggle(
                "widget-group-title-critical",
                critical
            );

            if (critical) {
                groupCritical = true;
            }
        }

        group.classList.toggle("widget-group-critical", groupCritical);
    }
}

function setupGroups(root = document) {
    const groups = root.getElementsByClassName("widget-type-group");

    if (groups.length == 0) {
        return;
    }

    for (let g = 0; g < groups.length; g++) {
        const group = groups[g];

        const content = group.querySelector(":scope > .widget-content");
        if (content === null) {
            continue;
        }

        const header = content.querySelector(
            ":scope > .widget-group-header > .widget-header"
        );
        const contents = content.querySelector(
            ":scope > .widget-group-contents"
        );

        if (header === null || contents === null) {
            continue;
        }

        const titles = header.querySelectorAll(":scope > .widget-group-tab-item > .widget-group-title");
        const tabs = contents.children;
        let current = 0;

        for (let t = 0; t < titles.length; t++) {
            const title = titles[t];

            if (title.dataset.titleUrl !== undefined) {
                title.addEventListener("mousedown", (event) => {
                    if (event.button != 1) {
                        return;
                    }

                    openURLInNewTab(title.dataset.titleUrl, false);
                    event.preventDefault();
                });
            }

            title.addEventListener("click", () => {
                if (t == current) {
                    if (title.dataset.titleUrl !== undefined) {
                        openURLInNewTab(title.dataset.titleUrl);
                    }

                    return;
                }

                for (let i = 0; i < titles.length; i++) {
                    titles[i].classList.remove("widget-group-title-current");
                    titles[i].setAttribute("aria-selected", "false");
                    tabs[i].classList.remove("widget-group-content-current");
                    tabs[i].setAttribute("aria-hidden", "true");
                }

                if (current < t) {
                    tabs[t].dataset.direction = "right";
                } else {
                    tabs[t].dataset.direction = "left";
                }

                current = t;

                title.classList.add("widget-group-title-current");
                title.setAttribute("aria-selected", "true");
                tabs[t].classList.add("widget-group-content-current");
                tabs[t].setAttribute("aria-hidden", "false");
            });
        }
    }

    syncGroupCriticalStates();
}

function setupLazyImages(root = document) {
    const images = root.querySelectorAll("img[loading=lazy]");

    if (images.length == 0) {
        return;
    }

    function imageFinishedTransition(image) {
        image.classList.add("finished-transition");
    }

    const initializeImages = () => {
        setTimeout(() => {
            for (let i = 0; i < images.length; i++) {
                const image = images[i];

                if (image.complete) {
                    image.classList.add("cached");
                    setTimeout(() => imageFinishedTransition(image), 1);
                } else {
                    image.addEventListener("load", () => {
                        image.classList.add("loaded");
                        setTimeout(() => imageFinishedTransition(image), 400);
                    });
                    image.addEventListener("error", () => {
                        image.classList.add("error");
                        imageFinishedTransition(image);
                    });
                }
            }
        }, 1);
    };

    if (root === document) {
        afterContentReady(initializeImages);
    } else {
        initializeImages();
    }
}

function setupCollapsibleLists(root = document) {
    const collapsibleLists = root.querySelectorAll(".list.collapsible-container");

    for (const list of collapsibleLists) {
        setupCollapsibleList(list);
    }
}

function setupCollapsibleGrids(root = document) {
    const collapsibleGridElements = root.querySelectorAll(".cards-grid.collapsible-container");
    const cleanupCallbacks = [];

    if (collapsibleGridElements.length == 0) {
        return cleanupCallbacks;
    }

    for (let i = 0; i < collapsibleGridElements.length; i++) {
        const gridElement = collapsibleGridElements[i];

        if (gridElement.dataset.collapseAfterRows === undefined) {
            continue;
        }

        const collapseAfterRows = parseInt(gridElement.dataset.collapseAfterRows);

        if (collapseAfterRows == -1) {
            continue;
        }

        const getCardsPerRow = () => {
            return parseInt(getComputedStyle(gridElement).getPropertyValue('--cards-per-row'));
        };

        const button = attachExpandToggleButton(gridElement);

        let cardsPerRow;

        const resolveCollapsibleItems = () => requestAnimationFrame(() => {
            const hideItemsAfterIndex = cardsPerRow * collapseAfterRows;

            if (hideItemsAfterIndex >= gridElement.children.length) {
                button.style.display = "none";
            } else {
                button.style.removeProperty("display");
            }

            let row = 0;

            for (let i = 0; i < gridElement.children.length; i++) {
                const child = gridElement.children[i];

                if (i >= hideItemsAfterIndex) {
                    child.classList.add("collapsible-item");
                    child.style.animationDelay = (row * 40).toString() + "ms";

                    if (i % cardsPerRow + 1 == cardsPerRow) {
                        row++;
                    }
                } else {
                    child.classList.remove("collapsible-item");
                    child.style.removeProperty("animation-delay");
                }
            }
        });

        const observer = new ResizeObserver(() => {
            if (!isElementVisible(gridElement)) {
                return;
            }

            const newCardsPerRow = getCardsPerRow();

            if (cardsPerRow == newCardsPerRow) {
                return;
            }

            cardsPerRow = newCardsPerRow;
            resolveCollapsibleItems();
        });

        const cleanup = () => observer.disconnect();

        if (root === document) {
            registerLiveWidgetCleanup(
                gridElement.closest("[data-widget-id]"),
                cleanup
            );
            afterContentReady(() => observer.observe(gridElement));
        } else {
            cleanupCallbacks.push(cleanup);
            observer.observe(gridElement);
        }
    }

    return cleanupCallbacks;
}

const pageReadiness = createPageReadiness(
    document.getElementById("page"),
    error => frontendDiagnosticError("page_ready_callback_error", error)
);

function afterContentReady(callback) {
    pageReadiness.afterReady(callback);
}

async function setupCalendars(root = document) {
    const elems = Array.from(root.getElementsByClassName("calendar"));

    if (elems.length === 0) {
        return [];
    }

    // Calendar is loaded lazily because most pages do not contain one.
    // Returning cleanup callbacks also lets live widget replacement stop
    // Calendar-owned timers before discarding the old DOM.
    const calendarModule = await import('./calendar.js');
    const cleanupCallbacks = [];

    for (const element of elems) {
        const calendar = calendarModule.default(element);

        if (calendar?.component?.suspend) {
            cleanupCallbacks.push(() => calendar.component.suspend());
        }
    }

    return cleanupCallbacks;
}

async function setupTimers(root = document) {
    const elems = Array.from(root.getElementsByClassName("timer"));
    if (elems.length == 0) return;

    const timer = await import('./timer.js');

    for (let i = 0; i < elems.length; i++) {
        await timer.default(elems[i]);
    }
}

async function setupStopwatches(root = document) {
    const elems = Array.from(root.getElementsByClassName("stopwatch"));
    if (elems.length === 0) return [];

    const stopwatch = await import('./stopwatch.js');
    const cleanupCallbacks = [];

    for (const element of elems) {
        const cleanup = stopwatch.default(element);
        if (typeof cleanup === "function") cleanupCallbacks.push(cleanup);
    }

    return cleanupCallbacks;
}

async function setupMinesweepers(root = document) {
    const elems = Array.from(root.getElementsByClassName("minesweeper"));
    if (elems.length === 0) return [];

    const minesweeper = await import('./minesweeper.js');
    const cleanupCallbacks = [];
    for (const element of elems) {
        const cleanup = minesweeper.default(element);
        if (typeof cleanup === "function") cleanupCallbacks.push(cleanup);
    }
    return cleanupCallbacks;
}

async function setupSudokus(root = document) {
    const elems = Array.from(root.getElementsByClassName("sudoku"));
    if (elems.length === 0) return [];

    const sudoku = await import('./sudoku.js');
    const cleanupCallbacks = [];
    for (const element of elems) {
        const cleanup = sudoku.default(element);
        if (typeof cleanup === "function") cleanupCallbacks.push(cleanup);
    }
    return cleanupCallbacks;
}

async function setup2048Games(root = document) {
    const elems = Array.from(root.getElementsByClassName("game-2048"));
    if (elems.length === 0) return [];

    const game2048 = await import("./2048.js");
    const cleanupCallbacks = [];
    for (const element of elems) {
        const cleanup = game2048.default(element);
        if (typeof cleanup === "function") cleanupCallbacks.push(cleanup);
    }
    return cleanupCallbacks;
}

async function setupTodos(root = document) {
    const elems = Array.from(root.getElementsByClassName("todo"));
    if (elems.length == 0) return;

    const todo = await import ('./todo.js');

    for (let i = 0; i < elems.length; i++){
        await todo.default(elems[i]);
    }
}

async function setupUnitConverters(root = document) {
    const elems = Array.from(
        root.getElementsByClassName("unit-converter")
    );
    if (elems.length == 0) return;

    const converter = await import('./unit-converter.js');

    for (let i = 0; i < elems.length; i++) {
        converter.default(elems[i]);
    }
}

async function setupCalculators(root = document) {
    const elems = Array.from(
        root.getElementsByClassName("calculator")
    );
    if (elems.length == 0) return;

    const calculator = await import('./calculator.js');

    for (let i = 0; i < elems.length; i++) {
        calculator.default(elems[i]);
    }
}

function setupTruncatedElementTitles(root = document) {
    const elements = root.querySelectorAll(".text-truncate, .single-line-titles .title, .text-truncate-2-lines, .text-truncate-3-lines");

    if (elements.length == 0) {
        return;
    }

    for (let i = 0; i < elements.length; i++) {
        const element = elements[i];
        if (element.getAttribute("title") === null)
            element.title = element.innerText.trim().replace(/\s+/g, " ");
    }
}

const liveWidgetCleanupCallbacks = new WeakMap();

function registerLiveWidgetCleanup(widgetElement, callback) {
    if (widgetElement === null) {
        return;
    }

    let callbacks = liveWidgetCleanupCallbacks.get(widgetElement);
    if (callbacks === undefined) {
        callbacks = [];
        liveWidgetCleanupCallbacks.set(widgetElement, callbacks);
    }

    callbacks.push(callback);
}

function cleanupLiveWidget(widgetElement) {
    cleanupPopoversWithin(widgetElement);

    const callbacks = liveWidgetCleanupCallbacks.get(widgetElement);
    if (callbacks === undefined) {
        return;
    }

    for (const callback of callbacks) {
        callback();
    }

    liveWidgetCleanupCallbacks.delete(widgetElement);
}

async function initializeContentRoot(root, diagnostics = false, registerCleanup = null) {
    const cleanupCallbacks = [];
    const collect = (...callbacks) => {
        if (registerCleanup) callbacks.forEach(registerCleanup);
        else cleanupCallbacks.push(...callbacks);
    };

    const runStage = (name, callback) => {
        if (diagnostics) {
            return runFrontendDiagnosticStage(name, callback);
        }

        return callback();
    };

    const runAsyncStage = async (name, callback) => {
        if (diagnostics) {
            return runFrontendDiagnosticAsyncStage(name, callback);
        }

        return callback();
    };

    runStage("popovers", () => setupPopovers(root));

    collect(...runStage("search_boxes", () => setupSearchBoxes(root, registerCleanup ? null : registerLiveWidgetCleanup)));

    collect(
        ...runStage("carousels", () => setupCarousels(root))
    );
    collect(
        ...runStage("status_bar_tickers", () => setupStatusBarTickers(root))
    );

    collect(
        ...runStage("widget_expanders", () => setupWidgetExpanders(root))
    );
    collect(
        ...runStage("image_expanders", () => setupImageExpanders(root))
    );
    collect(
        ...runStage("trivia", () => setupTrivia(root))
    );

    runStage("collapsible_lists", () => setupCollapsibleLists(root));

    collect(
        ...runStage("collapsible_grids", () => setupCollapsibleGrids(root))
    );
    collect(
        ...runStage("masonries", () => setupMasonries(root))
    );

    runStage("lazy_images", () => setupLazyImages(root));

    updateRelativeTimeForElements(
        root.querySelectorAll("[data-dynamic-relative-time]")
    );

    // Structural controls are ready before the first await. Optional modules
    // then initialize independently; a slow import cannot hold unrelated ones.
    const enhancements = await runPageEnhancements([
        ["presentation", () => runAsyncStage("presentation", () => setupPresentation(root))],
        ["calendars", () => runAsyncStage("calendars", () => setupCalendars(root))],
        ["stopwatches", () => runAsyncStage("stopwatches", () => setupStopwatches(root))],
        ["minesweepers", () => runAsyncStage("minesweepers", () => setupMinesweepers(root))],
        ["sudokus", () => runAsyncStage("sudokus", () => setupSudokus(root))],
        ["2048_games", () => runAsyncStage("2048_games", () => setup2048Games(root))],
    ], (name, error) => frontendDiagnosticError(`widget_initialize_${name}_error`, error));
    for (const callbacks of enhancements) collect(...callbacks);

    return cleanupCallbacks;
}

async function initializeExpandedContentRoot(root) {
    const cleanupCallbacks = await initializeContentRoot(root);

    cleanupCallbacks.push(() => cleanupPopoversWithin(root));

    return cleanupCallbacks;
}

async function initializeLiveWidget(widgetElement) {
    const cleanupCallbacks = await initializeContentRoot(widgetElement);

    setupTruncatedElementTitles(widgetElement);

    if (cleanupCallbacks.length > 0) {
        liveWidgetCleanupCallbacks.set(widgetElement, cleanupCallbacks);
    }
}

const liveWidgetUpdatesInFlight = new Set();
const liveWidgetUpdatesPending = new Set();

async function refreshLiveWidget(widgetID) {
    const refreshStarted = performance.now();
    const selector = `[data-widget-id="${CSS.escape(widgetID)}"]`;
    const currentWidget = document.querySelector(selector);

    frontendDiagnostic("widget_refresh_start", { widget: widgetID });

    // The application-wide SSE stream includes widgets from every page.
    // Ignore notifications for widgets that are not present on this page.
    if (currentWidget === null) {
        frontendDiagnostic(
            "widget_refresh_ignored_not_on_page",
            { widget: widgetID }
        );
        return;
    }

    if (liveWidgetUpdatesInFlight.has(widgetID)) {
        liveWidgetUpdatesPending.add(widgetID);
        frontendDiagnostic("widget_refresh_pending", { widget: widgetID });
        return;
    }

    liveWidgetUpdatesInFlight.add(widgetID);

    try {
        do {
            liveWidgetUpdatesPending.delete(widgetID);

            const fetchStarted = performance.now();
            frontendDiagnostic("widget_fetch_start", { widget: widgetID });

            const response = await fetch(
                `${pageData.baseURL}/api/widgets/${encodeURIComponent(widgetID)}/content/`
            );

            frontendDiagnostic("widget_fetch_complete", {
                widget: widgetID,
                status: response.status,
                elapsedMS: performance.now() - fetchStarted,
            });

            if (!response.ok) {
                console.error(
                    `Failed to refresh widget ${widgetID}: ${response.status} ${response.statusText}`
                );
                frontendDiagnostic("widget_refresh_error", {
                    widget: widgetID,
                    status: response.status,
                });
                return;
            }

            const bodyStarted = performance.now();
            const html = await response.text();

            frontendDiagnostic("widget_body_complete", {
                widget: widgetID,
                length: html.length,
                elapsedMS: performance.now() - bodyStarted,
            });

            const template = document.createElement("template");
            const parseStarted = performance.now();

            frontendDiagnostic(
                "widget_parse_start",
                { widget: widgetID },
                true
            );

            template.innerHTML = html.trim();

            frontendDiagnostic("widget_parse_complete", {
                widget: widgetID,
                elapsedMS: performance.now() - parseStarted,
            });

            const replacement = template.content.firstElementChild;
            if (replacement === null || replacement.dataset.widgetId !== widgetID) {
                console.error(`Invalid replacement content for widget ${widgetID}`);
                frontendDiagnostic("widget_replacement_invalid", {
                    widget: widgetID,
                });
                return;
            }

            const liveCurrentWidget = document.querySelector(selector);
            if (liveCurrentWidget === null) {
                frontendDiagnostic("widget_current_missing", {
                    widget: widgetID,
                });
                return;
            }

            const cleanupStarted = performance.now();
            frontendDiagnostic(
                "widget_cleanup_start",
                { widget: widgetID },
                true
            );

            const currentCalendar =
                liveCurrentWidget.querySelector(".calendar");
            const replacementCalendar =
                replacement.querySelector(".calendar");

            if (currentCalendar !== null && replacementCalendar !== null) {
                const displayedMonth =
                    currentCalendar.dataset.calendarDisplayedMonth;
                const selectedDate =
                    currentCalendar.dataset.calendarSelectedDate;

                if (displayedMonth) {
                    replacementCalendar.dataset.calendarDisplayedMonth =
                        displayedMonth;
                }

                if (selectedDate) {
                    replacementCalendar.dataset.calendarSelectedDate =
                        selectedDate;
                }
            }

            cleanupLiveWidget(liveCurrentWidget);

            frontendDiagnostic("widget_cleanup_complete", {
                widget: widgetID,
                elapsedMS: performance.now() - cleanupStarted,
            });

            const replaceStarted = performance.now();
            frontendDiagnostic(
                "widget_replace_start",
                { widget: widgetID },
                true
            );

            liveCurrentWidget.replaceWith(replacement);

            frontendDiagnostic("widget_replace_complete", {
                widget: widgetID,
                elapsedMS: performance.now() - replaceStarted,
            });

            const initializeStarted = performance.now();
            frontendDiagnostic(
                "widget_initialize_start",
                { widget: widgetID },
                true
            );

            await initializeLiveWidget(replacement);
            syncGroupCriticalStates();

            frontendDiagnostic("widget_initialize_complete", {
                widget: widgetID,
                elapsedMS: performance.now() - initializeStarted,
            });

            if (liveWidgetUpdatesPending.has(widgetID)) {
                frontendDiagnostic("widget_refresh_repeat_pending", {
                    widget: widgetID,
                });
            }
        } while (liveWidgetUpdatesPending.has(widgetID));

        frontendDiagnostic("widget_refresh_complete", {
            widget: widgetID,
            elapsedMS: performance.now() - refreshStarted,
        });
    } catch (error) {
        console.error(`Failed to refresh widget ${widgetID}:`, error);
        frontendDiagnostic("widget_refresh_error", {
            widget: widgetID,
            detail: error instanceof Error ? error.message : String(error),
        }, true);
    } finally {
        liveWidgetUpdatesPending.delete(widgetID);
        liveWidgetUpdatesInFlight.delete(widgetID);
    }
}

function setupLiveWidgetUpdates(reconcileProjectAnnouncements, initialWidgetIDs, requestRefresh = refreshLiveWidget, onOpen = () => {}) {
    if (typeof EventSource === "undefined") {
        frontendDiagnostic("live_updates_unsupported");
        return;
    }

    let events = null;
    let recoveryTimer = null;
    const intentionallyClosedEvents = new WeakSet();
    const recoveryDelay = 10000;

    function cancelRecovery(currentEvents, reason) {
        if (recoveryTimer === null) {
            return;
        }

        clearTimeout(recoveryTimer);
        recoveryTimer = null;

        frontendDiagnostic("live_updates_recovery_cancelled", {
            state: currentEvents.readyState,
            detail: reason,
        });
    }

    function scheduleRecovery(currentEvents) {
        if (recoveryTimer !== null) {
            return;
        }

        frontendDiagnostic("live_updates_recovery_scheduled", {
            state: currentEvents.readyState,
            detail: `delay_ms=${recoveryDelay}`,
        }, true);

        recoveryTimer = setTimeout(() => {
            recoveryTimer = null;

            if (events !== currentEvents ||
                intentionallyClosedEvents.has(currentEvents) ||
                currentEvents.readyState === EventSource.OPEN) {
                return;
            }

            frontendDiagnostic("live_updates_recovery_forced", {
                state: currentEvents.readyState,
                detail: `delay_ms=${recoveryDelay}`,
            }, true);

            intentionallyClosedEvents.add(currentEvents);
            currentEvents.close();

            if (events === currentEvents) {
                events = null;
            }

            connect();
        }, recoveryDelay);
    }

    function connect() {
        if (events !== null && events.readyState !== EventSource.CLOSED) {
            return;
        }

        frontendDiagnostic("live_updates_connect");

        const liveUpdateURL = new URL(
            `${pageData.baseURL}/api/live-updates`,
            window.location.href
        );

        const widgetIDs = new Set(initialWidgetIDs);
        document.querySelectorAll("[data-widget-id]").forEach((widgetElement) => {
            const widgetID = widgetElement.dataset.widgetId;
            if (/^\d+$/.test(widgetID)) {
                widgetIDs.add(widgetID);
            }
        });

        for (const widgetID of widgetIDs) {
            liveUpdateURL.searchParams.append("widget", widgetID);
        }

        if (widgetIDs.size === 0) liveUpdateURL.searchParams.append("widget", "");

        if (document.querySelector("[data-page-status]")) {
            liveUpdateURL.searchParams.set("page-status", pageData.dashboard.slice(1));
        }

        events = new EventSource(liveUpdateURL.toString());
        const currentEvents = events;

        currentEvents.addEventListener("page-status", event => {
            if (events !== currentEvents) return;

            let statuses;
            try {
                statuses = JSON.parse(event.data);
            } catch (error) {
                frontendDiagnosticError("page_status_parse_error", error);
                return;
            }

            if (!statuses || typeof statuses !== "object" || Array.isArray(statuses)) {
                return;
            }

            for (const link of document.querySelectorAll("[data-page-status]")) {
                const slug = link.dataset.pageStatus;
                if (!Object.hasOwn(statuses, slug) || typeof statuses[slug] !== "boolean") {
                    continue;
                }

                const degraded = statuses[slug];
                link.classList.toggle("nav-item-degraded", degraded);

                const indicator = link.querySelector(".nav-item-status");
                if (indicator) indicator.hidden = !degraded;
            }
        });
        if (reconcileProjectAnnouncements) {
            currentEvents.addEventListener("project-announcements", reconcileProjectAnnouncements);
        }

        currentEvents.addEventListener("open", () => {
            reconcileProjectAnnouncements?.();
            cancelRecovery(currentEvents, "native_reopen");

            onOpen();
            reconcileLoadingWidgets(document, requestRefresh);

            frontendDiagnostic("live_updates_open", {
                state: currentEvents.readyState,
            });
        });

        currentEvents.addEventListener("error", () => {
            if (intentionallyClosedEvents.has(currentEvents)) {
                return;
            }

            frontendDiagnostic("live_updates_error", {
                state: currentEvents.readyState,
            }, true);

            scheduleRecovery(currentEvents);
        });

        currentEvents.addEventListener("diagnostic", (event) => {
            let command;

            try {
                command = JSON.parse(event.data);
            } catch (error) {
                frontendDiagnosticError(
                    "diagnostic_command_invalid",
                    error,
                    { length: event.data.length }
                );
                return;
            }

            if (!Number.isSafeInteger(command.id) || command.id <= 0) {
                frontendDiagnostic("diagnostic_command_unsupported", {
                    detail: `invalid_id command=${String(command.command ?? "").slice(0, 128)}`,
                }, true);
                return;
            }

            if (![
                "performance_snapshot",
                "long_task_capture",
                "runtime_state",
            ].includes(command.command)) {
                frontendDiagnostic("diagnostic_command_unsupported", {
                    detail: String(command.command ?? "").slice(0, 128),
                }, true);
                return;
            }

            frontendDiagnostic("diagnostic_command_received", {
                commandID: command.id,
                detail: `id=${command.id} command=${command.command}`,
            }, true);

            switch (command.command) {
            case "performance_snapshot":
                captureFrontendPerformanceSnapshot(
                    `command_${command.id}`,
                    command.id
                );
                break;

            case "long_task_capture":
                frontendDiagnosticLongTaskCapture(30000, command.id);
                break;

            case "runtime_state": {
                const inFlight = [...liveWidgetUpdatesInFlight].sort();
                const pending = [...liveWidgetUpdatesPending].sort();
                const eventSourceState = currentEvents.readyState;
                const eventSourceStateName =
                    eventSourceState === EventSource.CONNECTING ? "connecting" :
                    eventSourceState === EventSource.OPEN ? "open" :
                    eventSourceState === EventSource.CLOSED ? "closed" : "unknown";

                frontendDiagnostic("runtime_state", {
                    commandID: command.id,
                    state: eventSourceState,
                    detail: [
                        `command=${command.id}`,
                        `visibility=${document.visibilityState}`,
                        `online=${navigator.onLine}`,
                        `event_source=${eventSourceStateName}`,
                        `in_flight=${inFlight.join(",") || "none"}`,
                        `pending=${pending.join(",") || "none"}`,
                    ].join(" ").slice(0, 256),
                    metrics: {
                        in_flight: inFlight.length,
                        pending: pending.length,
                    },
                }, true);
                break;
            }
            }

        });
        currentEvents.addEventListener("widget", (event) => {
            if (!/^\d+$/.test(event.data)) {
                frontendDiagnostic("live_update_invalid", {
                    length: event.data.length,
                });
                return;
            }

            frontendDiagnostic("live_update_received", {
                widget: event.data,
            });

            requestRefresh(event.data);
        });
    }

    function close(event) {
        if (events !== null) {
            cancelRecovery(events, "page_hide");
        }

        frontendDiagnostic("page_hide", {
            detail: `persisted=${event.persisted} visibility=${document.visibilityState}`,
        });

        if (events !== null && events.readyState !== EventSource.CLOSED) {
            frontendDiagnostic("live_updates_close", {
                state: events.readyState,
                detail: `persisted=${event.persisted}`,
            }, true);

            intentionallyClosedEvents.add(events);
            events.close();
        } else {
            frontendDiagnostic("live_updates_close", {
                state: events === null ? EventSource.CLOSED : events.readyState,
                detail: `persisted=${event.persisted} already_closed=true`,
            }, true);
        }
    }

    window.addEventListener("pagehide", close);

    window.addEventListener("pageshow", (event) => {
        if (!event.persisted) {
            return;
        }

        frontendDiagnostic("live_updates_restore", {
            detail: "persisted=true",
        }, true);

        connect();
    });

    connect();
}

function markPageContentReady() {
    pageReadiness.reveal();
}

function setupConfigEditorLinks() {
    const links = document.querySelectorAll("[data-check-config-editor]");
    if (links.length === 0) return;

    let expires = 0;
    let checking = false;
    const rename = label => links.forEach(link => { link.textContent = label; });
    async function refresh() {
        if (checking || Date.now() < expires) return;
        checking = true;
        try {
            const response = await fetch(`${pageData.baseURL}/api/config-inspector/editor/availability`, {
                mode: "same-origin",
                credentials: "same-origin",
                cache: "no-store",
                signal: AbortSignal.timeout(CONFIG_EDITOR_AVAILABILITY_TIMEOUT_MS),
            });
            if (!response.ok) {
                rename("Inspect config");
                return;
            }
            const capability = await response.json();
            expires = Date.parse(capability.expires);
            rename(expires > Date.now() && capability.writable > 0 ? "Edit config" : "Inspect config");
        } catch {
            rename("Inspect config");
        } finally {
            checking = false;
        }
    }

    // Expiry means the summary needs rechecking when the menu is used.
    const dashboardSwitcher = document.querySelector(".dashboard-switcher");
    dashboardSwitcher?.addEventListener("click", refresh);
    dashboardSwitcher?.addEventListener("keydown", event => {
        if (event.key === "Enter" || event.key === " ") void refresh();
    });
    document.querySelector(".mobile-navigation-page-links-input")?.addEventListener("change", event => {
        if (event.currentTarget.checked) void refresh();
    });
    window.addEventListener("pageshow", event => {
        if (event.persisted) void refresh();
    });
    void refresh();
}

async function setupPage() {
    const setupStarted = performance.now();
    frontendDiagnostic("page_setup_start");
    runFrontendDiagnosticStage("decorations", () => setupDecorations());
    setupConfigEditorLinks();
    runFrontendDiagnosticStage("release_announcement", () => setupReleaseAnnouncement());
    const reconcileProjectAnnouncements = setupProjectAnnouncements(pageData);

    runFrontendDiagnosticStage(
        "theme_picker",
        () => initThemePicker(pageData)
    );

    const pageElement = document.getElementById("page");
    const pageContentElement = document.getElementById("page-content");

    let pageContent;
    let queue;
    let initialLoadPending = true;
    let initializingFragments = 0;
    const loadController = new AbortController();
    const cancelLoad = event => {
        if (!initialLoadPending && !queue?.busy && initializingFragments === 0) return;
        if (event.persisted) {
            window.addEventListener('pageshow', () => window.location.reload(), { once: true });
        }
        loadController.abort();
    };
    window.addEventListener('pagehide', cancelLoad);

    try {
        pageContent = await fetchPageContent(pageData, loadController.signal);
    } catch (error) {
        initialLoadPending = false;
        if (loadController.signal.aborted) return;
        frontendDiagnosticError("page_content_load_error", error);
        const pageLoadError = pageElement.querySelector(".page-load-error");
        if (pageLoadError) {
            pageLoadError.hidden = false;
            pageLoadError.querySelector('[data-page-retry]')?.addEventListener('click', () => window.location.reload(), { once: true });
        }
        markPageContentReady();
        return;
    }

    const parseStarted = performance.now();
    frontendDiagnostic("page_parse_start", {}, true);
    pageContentElement.innerHTML = pageContent;
    frontendDiagnostic("page_parse_complete", {
        elapsedMS: performance.now() - parseStarted,
    });

    const slots = [...pageContentElement.querySelectorAll('[data-page-widget-slot]')];
    const slotIDs = slot => (slot.dataset.pageWidgetRenderIds ?? slot.dataset.pageWidgetSlot).split(' ').filter(id => /^\d+$/.test(id));
    const initializingIDs = new Set(slots.flatMap(slotIDs));
    const pendingUpdates = new Set();
    const requestRefresh = id => {
        if (initializingIDs.has(id)) pendingUpdates.add(id);
        else refreshLiveWidget(id);
    };

    // The initial document contains the shell and footer, but no page widget
    // content. Initialize it once, independently from the arriving fragments.
    const shellInitialization = runPageEnhancements([
        ["footer_micro_clocks", () => runFrontendDiagnosticStage("footer_micro_clocks", () => setupFooterMicroClocks())],
        ["relative_time", () => runFrontendDiagnosticStage("relative_time", () => setupDynamicRelativeTime())],
        ["shell", () => initializeContentRoot(document, true)],
    ], (name, error) => frontendDiagnosticError(`page_initialize_${name}_error`, error));
    for (const slot of slots) {
        slot.className = 'page-widget-slot';
        slot.setAttribute('role', 'status');
        slot.setAttribute('aria-busy', 'true');
        slot.textContent = 'Loading widget…';
    }

    markPageContentReady();
    frontendDiagnostic("page_content_ready", {
        elapsedMS: performance.now() - setupStarted,
    }, true);
    setTimeout(() => setupTruncatedElementTitles(), 50);
    setTimeout(() => document.body.classList.add("page-columns-transitioned"), 300);

    // Buffer notifications for widgets whose initial DOM isn't ready yet.
    // Subscribe once to the known page IDs including nested render targets.
    let liveUpdatesOpened = false;
    try {
        setupLiveWidgetUpdates(reconcileProjectAnnouncements, initializingIDs, requestRefresh, () => {
            liveUpdatesOpened = true;
        });
    } catch (error) {
        frontendDiagnosticError("page_initialize_live_updates_error", error);
    }

    async function initializeFragment(nodes, ids) {
        const started = performance.now();
        const scopes = createContentScopes(nodes);
        await Promise.all(scopes.map(async scope => {
            const register = callback => {
                if (typeof callback === 'function' && scope.owner) {
                    registerLiveWidgetCleanup(scope.owner, callback);
                }
            };
            await runPageEnhancements([
                ["structure", async () => {
                    register(setupClocks(scope));
                    register(setupAnalogClocks(scope));
                    setupGroups(scope);
                    await initializeContentRoot(scope, false, register);
                    setupTruncatedElementTitles(scope);
                }],
                ["timers", () => setupTimers(scope)],
                ["todos", () => setupTodos(scope)],
                ["unit_converters", () => setupUnitConverters(scope)],
                ["calculators", () => setupCalculators(scope)],
            ], (name, error) => frontendDiagnosticError(`page_initialize_${name}_error`, error));
        }));
        if (loadController.signal.aborted) return;
        // Replay only the latest coalesced notification per target. Reconcile
        // initially loading widgets even if their update preceded subscription.
        const refreshIDs = new Set();
        for (const id of ids) {
            initializingIDs.delete(id);
            if (pendingUpdates.delete(id)) refreshIDs.add(id);
        }
        if (liveUpdatesOpened) {
            for (const scope of scopes) reconcileLoadingWidgets(scope, id => refreshIDs.add(id));
        }
        for (const id of refreshIDs) requestRefresh(id);
        frontendDiagnostic("page_widget_initialize_complete", {
            widget: ids[0],
            elapsedMS: performance.now() - started,
        });
    }

    async function loadSlot(slot) {
        const id = slot.dataset.pageWidgetSlot;
        const ids = slotIDs(slot);
        slot.setAttribute('aria-busy', 'true');
        slot.textContent = 'Loading widget…';
        try {
            const html = await fetchHTMLContent(
                `${pageData.baseURL}/api/pages/${encodeURIComponent(pageData.slug)}/widgets/${id}/content/`,
                { signal: loadController.signal,
                    report: (event, fields) => frontendDiagnostic(`page_widget_fetch_${event}`, { widget: id, ...fields }) }
            );
            loadController.signal.throwIfAborted();
            // As with the legacy page innerHTML assignment, scripts parsed by
            // innerHTML remain inert. Preserve raw HTML with multiple roots.
            const fragment = document.createElement('div');
            fragment.innerHTML = html;
            const nodes = [...fragment.childNodes];
            slot.replaceWith(...nodes);
            // Initialization is independent of the network queue. Handle any
            // rejection immediately, even while other fragments are loading.
            initializingFragments++;
            const initialization = initializeFragment(nodes, ids).catch(error => {
                frontendDiagnosticError('page_widget_initialize_error', error, { widget: id });
            }).finally(() => { initializingFragments--; });
            return { initialization };
        } catch (error) {
            if (loadController.signal.aborted) return;
            frontendDiagnosticError('page_widget_load_error', error, { widget: id });
            slot.setAttribute('aria-busy', 'false');
            slot.textContent = 'Unable to load widget. ';
            const retry = document.createElement('button');
            retry.type = 'button';
            retry.className = 'glance-button';
            retry.textContent = 'Retry';
            retry.addEventListener('click', () => {
                if ([401, 403, 404].includes(error.status)) {
                    window.location.reload();
                    return;
                }
                retry.disabled = true;
                queue.enqueue(slot).then(result => result?.initialization).catch(error => {
                    frontendDiagnosticError('page_widget_initialize_error', error, { widget: id });
                });
            }, { once: true });
            slot.append(retry);
        }
    }

    queue = createContentQueue({ signal: loadController.signal, priority: slotPriority, load: loadSlot });
    try {
        const results = await Promise.all(slots.map(slot => queue.enqueue(slot)));
        await Promise.all([shellInitialization, ...results.map(result => result?.initialization)]);
    } finally {
        initialLoadPending = false;
        if (!loadController.signal.aborted) {
            pageElement.dataset.enhancementsReady = "true";
            frontendDiagnostic("page_setup_complete", {
                elapsedMS: performance.now() - setupStarted,
            }, true);
            captureFrontendPerformanceSnapshot("page_setup_complete");
        }
    }
}

setupPage();
