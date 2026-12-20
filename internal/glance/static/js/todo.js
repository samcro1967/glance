import { elem, fragment } from "./templating.js";
import { animateReposition } from "./animations.js";
import { clamp, Vec2, toggleableEvents } from "./utils.js";
import { getSharedTodoList, newTodoTaskID } from "./todo-state.js";

const trashIconSvg = `<svg fill="currentColor" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16">
  <path fill-rule="evenodd" d="M5 3.25V4H2.75a.75.75 0 0 0 0 1.5h.3l.815 8.15A1.5 1.5 0 0 0 5.357 15h5.285a1.5 1.5 0 0 0 1.493-1.35l.815-8.15h.3a.75.75 0 0 0 0-1.5H11v-.75A2.25 2.25 0 0 0 8.75 1h-1.5A2.25 2.25 0 0 0 5 3.25Zm2.25-.75a.75.75 0 0 0-.75.75V4h3v-.75a.75.75 0 0 0-.75-.75h-1.5ZM6.05 6a.75.75 0 0 1 .787.713l.275 5.5a.75.75 0 0 1-1.498.075l-.275-5.5A.75.75 0 0 1 6.05 6Zm3.9 0a.75.75 0 0 1 .712.787l-.275 5.5a.75.75 0 0 1-1.498-.075l.275-5.5a.75.75 0 0 1 .786-.711Z" clip-rule="evenodd" />
</svg>`;

export default async function(element) {
    const id = element.dataset.todoId;
    const state = getSharedTodoList(id);
    element.swapWith(Todo(state));
    await state.refresh();
}

function itemAnim(height, entrance = true) {
    const visible = { height: height + "px", opacity: 1 };
    const hidden  = { height: "0", opacity: 0, padding: "0" };

    return {
        keyframes: [
            entrance ? hidden : visible,
            entrance ? visible : hidden
        ],
        options: { duration: 200, easing: "ease" }
    }
}

function inputMarginAnim(entrance = true) {
    const amount = "1.5rem";

    return {
        keyframes: [
            { marginBottom: entrance ? "0px" : amount },
            { marginBottom: entrance ? amount : "0" }
        ],
        options: { duration: 200, easing: "ease", fill: "forwards" }
    }
}

function Item(data, onUpdate, onDelete, onEscape, onDragStart) {
    let item, input, inputArea, checkbox;
    let draft = null;
    let editTimer = null;

    const serializable = {
        id: data.id,
        text: data.text,
        checked: data.checked,
    };

    function flushText() {
        clearTimeout(editTimer);
        editTimer = null;
        if (!draft) return;

        const operation = draft;
        draft = null;
        onUpdate(operation);
    }

    function cancelDraft() {
        clearTimeout(editTimer);
        editTimer = null;
        draft = null;
    }

    item = elem().classes("todo-item", "flex", "gap-10", "items-center").append(
        checkbox = elem("input")
            .classes("todo-item-checkbox", "shrink-0")
            .styles({ marginTop: "-0.1rem" })
            .attrs({ type: "checkbox" })
            .tap(self => self.checked = serializable.checked)
            .on("change", event => {
                const previous = serializable.checked;
                serializable.checked = event.target.checked;

                onUpdate({
                    type: "check", id: serializable.id,
                    previous, value: serializable.checked,
                });
            }),

        input = autoScalingTextarea(textarea => inputArea = textarea
            .classes("todo-item-text")
            .attrs({ placeholder: "empty task", spellcheck: "false" })
            .on("keydown", event => {
                if (event.key === "Enter") {
                    event.preventDefault();
                    flushText();
                } else if (event.key === "Escape") {
                    event.preventDefault();
                    onEscape();
                }
            })
            .on("blur", flushText)
            .on("input", () => {
                if (!draft) {
                    draft = {
                        type: "edit",
                        id: serializable.id,
                        previous: serializable.text,
                        value: inputArea.value,
                    };
                }

                serializable.text = inputArea.value;
                draft.value = serializable.text;

                clearTimeout(editTimer);
                editTimer = setTimeout(flushText, 500);
            })
        ).classes("min-width-0", "grow").append(
            elem()
                .classes("todo-item-drag-handle")
                .on("mousedown", event => onDragStart(event, item))
        ),

        elem("button")
            .classes("todo-item-delete", "glance-icon-button", "glance-button-quiet", "shrink-0")
            .html(trashIconSvg)
            .on("click", () => onDelete(item))
    );

    input.component.setValue(serializable.text);

    return item.component({
        focusInput: () => inputArea.focus(),
        serialize: () => ({ ...serializable }),
        hasDraft: () => draft !== null,
        flushText,
        cancelDraft,

        update(next) {
            serializable.checked = next.checked;
            checkbox.checked = next.checked;

            if (!draft && serializable.text !== next.text) {
                serializable.text = next.text;
                input.component.setValue(next.text);
            }
        },
    });
}

// Ordinary dashboard navigation must wait for intentional task changes.
// Browser-controlled exits retain the unsaved-change warning.
const navigationGuards = new Set();
let navigationPending = false;

function registerNavigationGuard(guard) {
    navigationGuards.add(guard);
    if (navigationGuards.size !== 1) return;

    const hasPending = () =>
        Array.from(navigationGuards).some(guard => guard.hasPending());

    const flushDrafts = () => {
        for (const guard of navigationGuards) guard.flushDrafts();
    };

    document.addEventListener("click", async event => {
        if (event.defaultPrevented || event.button !== 0 ||
            event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;

        const link = event.target.closest(
            "a.nav-item, [data-dashboard-menu-section=navigation] a.dashboard-switcher-link"
        );
        if (!link || (link.target && link.target !== "_self") ||
            link.hasAttribute("download") || link.origin !== location.origin) return;

        if (!navigationPending && !hasPending()) return;
        event.preventDefault();
        if (navigationPending) return;

        const destination = link.href;
        navigationPending = true;

        try {
            do {
                const results = await Promise.all(
                    Array.from(navigationGuards, guard => guard.flushAndWait())
                );
                if (results.some(result => !result)) return;
            } while (hasPending());

            window.location.assign(destination);
        } finally {
            navigationPending = false;
        }
    });

    window.addEventListener("beforeunload", event => {
        flushDrafts();
        if (hasPending()) {
            event.preventDefault();
            event.returnValue = "";
        }
    });

    document.addEventListener("visibilitychange", () => {
        if (document.visibilityState === "hidden") flushDrafts();
    });

    window.addEventListener("pagehide", flushDrafts);
}

function Todo(state) {
    let items, input, inputArea, inputContainer, lastAddedItem;
    let reorderable;
    let latest = null;
    let queuedForRemoval = 0;
    let isDragging = false;
    let processing = false;
    let processingPromise = null;
    let mutationError = false;
    let loadError = false;
    const operations = [];

    const taskElements = () => Array.from(reorderable.querySelectorAll(".todo-item"));
    const hasDraft = () => taskElements().some(item => item.component?.hasDraft?.());

    function flushDrafts() {
        for (const item of taskElements()) item.component?.flushText?.();
    }

    function showStatus() {
        const error = mutationError || loadError;
        status.showIf(error || processing);
        status.classesIf(error, "color-negative");
        retryButton.showIf(error);
        discardButton.showIf(mutationError);

        if (mutationError) {
            statusText.text("Task change not saved. Retry or reload the list to discard unsaved changes.");
        } else if (loadError) {
            statusText.text("Unable to synchronize tasks. Retry to reconnect.");
        } else if (processing) {
            statusText.text("Saving task changes…");
        } else {
            statusText.text("");
        }
    }

    function reconcile() {
        if (latest === null || processing || operations.length ||
            hasDraft() || isDragging || queuedForRemoval) return;

        const existing = new Map(
            Array.from(items.children).map(item => [
                item.component.serialize().id, item,
            ])
        );
        const wanted = new Set(latest.map(task => task.id));

        for (const [id, item] of existing) {
            if (!wanted.has(id)) {
                if (item === lastAddedItem) lastAddedItem = null;
                item.remove();
            }
        }

        latest.forEach((task, index) => {
            const item = existing.get(task.id) || newItem(task);
            item.component.update(task);

            if (items.children[index] !== item) {
                items.insertBefore(item, items.children[index] || null);
            }
        });

        inputContainer.classesIf(latest.length > 0, "margin-bottom-15");
    }

    function processOperations() {
        if (processingPromise) return processingPromise;
        if (mutationError) return Promise.resolve(false);
        if (!operations.length) return Promise.resolve(true);

        processing = true;
        showStatus();

        processingPromise = (async () => {
            try {
                while (operations.length) {
                    await state.mutate(operations[0]);
                    operations.shift();
                }
                return true;
            } catch {
                mutationError = true;
                return false;
            } finally {
                processing = false;
                processingPromise = null;
                showStatus();
                reconcile();
            }
        })();

        return processingPromise;
    }

    function submit(operation) {
        operations.push(operation);
        processOperations();
    }

    const onDragEnd = () => {
        isDragging = false;
        queueMicrotask(reconcile);
    };

    const onDragStart = (event, element) => {
        isDragging = true;
        reorderable.component.onDragStart(event, element);
    };

    const onItemRepositioned = element => {
        const next = element.nextElementSibling;
        submit({
            type: "move",
            id: element.component.serialize().id,
            beforeID: next ? next.component.serialize().id : null,
        });
    };

    const onItemDelete = item => {
        if (lastAddedItem === item) lastAddedItem = null;
        item.component.cancelDraft();
        const id = item.component.serialize().id;
        const height = item.clientHeight;

        queuedForRemoval++;
        submit({ type: "delete", id });

        item.animate(itemAnim(height, false), () => {
            item.remove();
            queuedForRemoval--;
            reconcile();
        });

        if (items.children.length - queuedForRemoval === 0)
            inputContainer.animate(inputMarginAnim(false));
    };

    const newItem = data => Item(
        data, submit, onItemDelete,
        () => inputArea.focus(), onDragStart
    );

    function addNewItem(text, prepend) {
        const before = items.children.length;
        const data = { id: newTodoTaskID(), text, checked: false };
        const item = lastAddedItem = newItem(data);

        prepend ? items.prepend(item) : items.append(item);
        submit({ type: "add", id: data.id, text, prepend });
        item.animate(itemAnim(item.clientHeight));

        if (before === 0) inputContainer.animate(inputMarginAnim());
    }

    function handleInputKeyDown(event) {
        switch (event.key) {
            case "Enter": {
                event.preventDefault();
                const value = event.target.value.trim();
                if (!value || latest === null) return;
                addNewItem(value, event.ctrlKey);
                input.component.setValue("");
                break;
            }
            case "Escape":
                event.target.blur();
                break;
            case "ArrowDown":
                if (!lastAddedItem) return;
                event.preventDefault();
                lastAddedItem.component.focusInput();
                break;
        }
    }

    items = elem().classes("todo-items");

    const statusText = elem("span");
    const retryButton = elem("button")
        .classes("glance-button")
        .attrs({ type: "button" })
        .text("Retry")
        .on("click", () => {
            if (mutationError) {
                mutationError = false;
                processOperations();
            } else {
                state.refresh();
            }
        });

    const discardButton = elem("button")
        .classes("glance-button", "glance-button-quiet")
        .attrs({ type: "button" })
        .text("Reload list")
        .on("click", async () => {
            if (processing) return;
            operations.length = 0;
            mutationError = false;
            for (const item of items.children) item.component.cancelDraft();
            reconcile();
            showStatus();
            await state.refresh();
        });

    const status = elem()
        .classes("size-h6", "margin-top-10")
        .attrs({ role: "status" })
        .append(
            statusText,
            elem().classes("flex", "gap-10", "margin-top-5")
                .append(retryButton, discardButton)
        )
        .hide();

    const content = fragment().append(
        inputContainer = elem()
            .classes("todo-input", "flex", "gap-10", "items-center")
            .styles({ paddingRight: "2.5rem" })
            .append(
                elem().classes("todo-plus-icon", "shrink-0"),
                input = autoScalingTextarea(textarea => inputArea = textarea
                    .on("keydown", handleInputKeyDown)
                    .attrs({ placeholder: "Add a task", spellcheck: "false" })
                    .disable()
                ).classes("grow", "min-width-0")
            ),

        reorderable = verticallyReorderable(items, onItemRepositioned, onDragEnd, true),
        status
    );

    state.subscribe((value, error) => {
        if (value !== null) {
            latest = value;
            inputArea.enable();
        }

        loadError = Boolean(error);
        showStatus();
        reconcile();
    });

    registerNavigationGuard({
        hasPending: () => processing || operations.length > 0 || hasDraft(),
        flushDrafts,
        flushAndWait() {
            flushDrafts();
            return processOperations();
        },
    });

    return content;
}


// See https://css-tricks.com/the-cleanest-trick-for-autogrowing-textareas/
function autoScalingTextarea(yieldTextarea = null) {
    let textarea, mimic;

    const updateMimic = (newValue) => mimic.text(newValue + ' ');
    const container = elem().classes("auto-scaling-textarea-container").append(
        textarea = elem("textarea")
            .classes("auto-scaling-textarea")
            .on("input", () => updateMimic(textarea.value)),
        mimic = elem().classes("auto-scaling-textarea-mimic")
    )

    if (typeof yieldTextarea === "function") yieldTextarea(textarea);

    return container.component({ setValue: (newValue) => {
        textarea.value = newValue;
        updateMimic(newValue);
    }});
}

export function verticallyReorderable(itemsContainer, onItemRepositioned, onDragEnd, commitOnDrop = false) {
    const classToAddToDraggedItem = "is-being-dragged";

    const currentlyBeingDragged = {
        element: null,
        initialIndex: null,
        clientOffset: Vec2.new(),
    };

    const decoy = {
        element: null,
        currentIndex: null,
    };

    const draggableContainer = {
        element: null,
        initialRect: null,
    };

    const lastClientPos = Vec2.new();
    let initialScrollY = null;
    let addDocumentEvents, removeDocumentEvents;

    const handleReposition = (event) => {
        if (currentlyBeingDragged.element == null) return;

        if (event.clientY !== undefined && event.clientX !== undefined)
            lastClientPos.setFromEvent(event);

        const client = lastClientPos;
        const container = draggableContainer;
        const item = currentlyBeingDragged;

        const scrollOffset = window.scrollY - initialScrollY;
        const offsetY = client.y - container.initialRect.y - item.clientOffset.y + scrollOffset;
        const offsetX = client.x - container.initialRect.x - item.clientOffset.x;

        const scrollbarWidth = window.innerWidth - document.documentElement.clientWidth;
        const viewportWidth = window.innerWidth - scrollbarWidth;

        const confinedX = clamp(
            offsetX,
            -container.initialRect.x,
            viewportWidth - container.initialRect.x - container.initialRect.width
        );

        container.element.styles({
            transform: `translate(${confinedX}px, ${offsetY}px)`,
        });

        const containerTop = client.y - item.clientOffset.y;
        const containerBottom = client.y + container.initialRect.height - item.clientOffset.y;

        let swapWithLast = true;
        let swapWithIndex = null;

        for (let i = 0; i < itemsContainer.children.length; i++) {
            const childRect = itemsContainer.children[i].getBoundingClientRect();
            const topThreshold = childRect.top + childRect.height * .6;
            const bottomThreshold = childRect.top + childRect.height * .4;

            if (containerBottom > topThreshold) {
                if (containerTop < bottomThreshold && i != decoy.currentIndex) {
                    swapWithIndex = i;
                    swapWithLast = false;
                    break;
                }
                continue;
            };

            swapWithLast = false;

            if (i == decoy.currentIndex || i-1 == decoy.currentIndex) break;
            swapWithIndex = (i < decoy.currentIndex) ? i : i-1;
            break;
        }

        const lastItemIndex = itemsContainer.children.length - 1;

        if (swapWithLast && decoy.currentIndex != lastItemIndex)
            swapWithIndex = lastItemIndex;

        if (swapWithIndex === null)
            return;

        const diff = swapWithIndex - decoy.currentIndex;
        if (Math.abs(diff) > 1) {
            swapWithIndex = decoy.currentIndex + Math.sign(diff);
        }

        const siblingToSwapWith = itemsContainer.children[swapWithIndex];

        if (siblingToSwapWith.isCurrentlyAnimating) return;

        const animateDecoy = animateReposition(decoy.element);
        const animateChild = animateReposition(
            siblingToSwapWith,
            () => {
                siblingToSwapWith.isCurrentlyAnimating = false;
                handleReposition({
                    clientX: client.x,
                    clientY: client.y,
                });
            }
        );

        siblingToSwapWith.isCurrentlyAnimating = true;

        if (swapWithIndex > decoy.currentIndex)
            decoy.element.before(siblingToSwapWith);
         else
            decoy.element.after(siblingToSwapWith);

        decoy.currentIndex = itemsContainer.children.indexOf(decoy.element);

        animateDecoy();
        animateChild();
    }

    const handleRelease = (event) => {
        if (event.buttons != 0) return;

        removeDocumentEvents();
        const item = currentlyBeingDragged;
        const element = item.element;
        const initialIndex = item.initialIndex;
        const finalIndex = decoy.currentIndex;
        const changed = initialIndex !== finalIndex;
        element.styles({ pointerEvents: "none" });
        const animate = animateReposition(element, () => {
            item.element = null;
            element
                .clearClasses(classToAddToDraggedItem)
                .clearStyles("pointer-events");

            if (typeof onDragEnd === "function") onDragEnd(element);

            if (!commitOnDrop && changed && typeof onItemRepositioned === "function")
                onItemRepositioned(element, initialIndex, finalIndex);
        });

        decoy.element.swapWith(element);
        draggableContainer.element.append(decoy.element);
        draggableContainer.element.clearStyles("transform", "width");

        item.element = null;
        decoy.element.remove();

        if (commitOnDrop && changed && typeof onItemRepositioned === "function")
            onItemRepositioned(element, initialIndex, finalIndex);

        animate();
    }

    const preventDefault = (event) => {
        event.preventDefault();
    };

    const handleGrab = (event, element) => {
        if (currentlyBeingDragged.element != null) return;

        event.preventDefault();

        const item = currentlyBeingDragged;
        if (item.element != null) return;

        addDocumentEvents();
        initialScrollY = window.scrollY;
        const client = lastClientPos.setFromEvent(event);
        const elementRect = element.getBoundingClientRect();

        item.element = element;
        item.initialIndex = decoy.currentIndex = itemsContainer.children.indexOf(element);
        item.clientOffset.set(client.x - elementRect.x, client.y - elementRect.y);

        // We use getComputedStyle here to get width and height because .clientWidth and .clientHeight
        // return integers and not the real float values, which can cause the decoy to be off by a pixel
        const elementStyle = getComputedStyle(element);
        const initialWidth = elementStyle.width;

        decoy.element = elem().classes("drag-and-drop-decoy").styles({
            height: elementStyle.height,
            width: initialWidth,
        });

        const container = draggableContainer;

        element.swapWith(decoy.element);
        container.element.append(element);
        element.classes(classToAddToDraggedItem);

        decoy.element.animate({
            keyframes: [{ transform: "scale(.9)", opacity: 0, offset: 0 }],
            options: { duration: 300, easing: "ease" }
        })

        container.element.styles({ width: initialWidth, transform: "none" });
        container.initialRect = container.element.getBoundingClientRect();

        const offsetY = elementRect.y - container.initialRect.y;
        const offsetX = elementRect.x - container.initialRect.x;

        container.element.styles({ transform: `translate(${offsetX}px, ${offsetY}px)` });
    }

    [addDocumentEvents, removeDocumentEvents] = toggleableEvents(document, {
        "mousemove": handleReposition,
        "scroll": handleReposition,
        "mousedown": preventDefault,
        "contextmenu": preventDefault,
        "mouseup": handleRelease,
    });

    return elem().classes("drag-and-drop-container").append(
        itemsContainer,
        draggableContainer.element = elem().classes("drag-and-drop-draggable")
    ).component({
        onDragStart: handleGrab
    });
}
