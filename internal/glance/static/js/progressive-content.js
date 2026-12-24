// A page owns one bounded queue, including manually retried fragments. Lower
// non-negative priorities run first; 0 is already the best score. A
// completed response releases its network slot before optional initialization.
export function createContentQueue({ limit = 4, signal, priority, load }) {
    const pending = [];
    let active = 0;
    const pump = () => {
        if (signal.aborted) {
            for (const entry of pending.splice(0)) entry.resolve();
            return;
        }
        while (active < limit && pending.length) {
            let best = 0;
            let bestPriority = priority(pending[0].item);
            for (let i = 1; i < pending.length && bestPriority !== 0; i++) {
                const candidatePriority = priority(pending[i].item);
                if (candidatePriority < bestPriority) {
                    best = i;
                    bestPriority = candidatePriority;
                }
            }
            const { item, resolve, reject } = pending.splice(best, 1)[0];
            active++;
            Promise.resolve().then(() => {
                if (!signal.aborted) return load(item);
            }).then(resolve, reject).finally(() => {
                active--;
                pump();
            });
        }
    };
    signal.addEventListener('abort', pump, { once: true });
    return {
        enqueue(item) {
            return new Promise((resolve, reject) => {
                pending.push({ item, resolve, reject });
                // Batch synchronously enqueued items before selecting priorities.
                queueMicrotask(pump);
            });
        },
        get busy() { return active !== 0 || pending.length !== 0; },
    };
}

// Scope existing selectors to the original widget roots, without adding a
// wrapper that would change CSS, custom HTML, or layout. Nested widget roots
// own their own initializer and cleanup callbacks.
export function createContentScopes(nodes) {
    const roots = [...nodes].filter(node => node.nodeType === 1);
    const all = (elements, selector) => elements.flatMap(element => [
        ...(element.matches(selector) ? [element] : []),
        ...element.querySelectorAll(selector),
    ]);
    const owners = all(roots, '[data-widget-id]');
    const scopeFor = (elements, owner) => {
        const querySelectorAll = selector => all(elements, selector)
            .filter(element => element.closest('[data-widget-id]') === owner);
        return {
            owner,
            querySelectorAll,
            querySelector: selector => querySelectorAll(selector)[0] ?? null,
            getElementsByClassName: name => querySelectorAll('.' + name),
        };
    };
    return [scopeFor(roots, null), ...owners.map(owner => scopeFor([owner], owner))];
}

export function slotPriority(slot) {
    const rect = slot.getBoundingClientRect();
    if (!slot.getClientRects().length) return Number.MAX_SAFE_INTEGER;
    if (rect.bottom >= 0 && rect.top <= window.innerHeight) return 0;
    return Math.max(0, rect.top - window.innerHeight, -rect.bottom) + 1;
}
