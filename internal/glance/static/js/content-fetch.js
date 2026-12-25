// Fetch complete HTML fragments without treating an actively progressing
// response as a timeout. The overall deadline includes the bounded retry.
const DEFAULT_HEADERS_TIMEOUT_MS = 30000;
const DEFAULT_BODY_IDLE_TIMEOUT_MS = 30000;
const DEFAULT_OVERALL_TIMEOUT_MS = 180000;
const RETRY_DELAY_MS = 500;

function waitForRetry(signal, delay) {
    return new Promise((resolve, reject) => {
        signal.throwIfAborted();
        const timer = setTimeout(() => {
            signal.removeEventListener('abort', abort);
            resolve();
        }, delay);
        function abort() {
            clearTimeout(timer);
            reject(signal.reason);
        }
        signal.addEventListener('abort', abort, { once: true });
    });
}

export async function fetchHTMLContent(url, {
    signal,
    headersTimeoutMS = DEFAULT_HEADERS_TIMEOUT_MS,
    bodyIdleTimeoutMS = DEFAULT_BODY_IDLE_TIMEOUT_MS,
    overallTimeoutMS = DEFAULT_OVERALL_TIMEOUT_MS,
    retryDelayMS = RETRY_DELAY_MS,
    report = () => {},
} = {}) {
    const controller = new AbortController();
    const cancel = () => controller.abort(signal.reason);
    if (signal?.aborted) cancel();
    else signal?.addEventListener('abort', cancel, { once: true });

    const timeout = phase => controller.abort(new DOMException(
        `Content request timed out (${phase})`, 'TimeoutError'
    ));
    const overallTimer = setTimeout(() => timeout('overall deadline'), overallTimeoutMS);
    let phaseTimer;
    const armPhaseTimer = (phase, duration) => {
        clearTimeout(phaseTimer);
        phaseTimer = setTimeout(() => timeout(phase), duration);
    };

    try {
        for (let attempt = 0; ; attempt++) {
            controller.signal.throwIfAborted();
            let phase = 'response headers';
            const started = performance.now();
            report('start');
            try {
                armPhaseTimer(phase, headersTimeoutMS);
                const response = await fetch(url, { signal: controller.signal, priority: 'high' });
                clearTimeout(phaseTimer);
                controller.signal.throwIfAborted();
                report('response', { status: response.status, elapsedMS: performance.now() - started });

                if (!response.ok) {
                    // Never retry HTTP errors, including authorization errors.
                    const error = new Error(`Failed to load content: HTTP ${response.status}`);
                    error.status = response.status;
                    throw error;
                }

                phase = 'response body';
                const bodyStarted = performance.now();
                const chunks = [];
                const decoder = new TextDecoder();
                if (response.body !== null) {
                    const reader = response.body.getReader();
                    try {
                        armPhaseTimer('response body inactivity', bodyIdleTimeoutMS);
                        for (;;) {
                            const { done, value } = await reader.read();
                            controller.signal.throwIfAborted();
                            if (done) break;
                            if (value.byteLength === 0) continue;
                            armPhaseTimer('response body inactivity', bodyIdleTimeoutMS);
                            chunks.push(decoder.decode(value, { stream: true }));
                        }
                        chunks.push(decoder.decode());
                    } finally {
                        reader.releaseLock();
                    }
                }
                clearTimeout(phaseTimer);
                const content = chunks.join('');
                report('complete', { length: content.length, elapsedMS: performance.now() - bodyStarted });
                return content;
            } catch (error) {
                clearTimeout(phaseTimer);
                controller.signal.throwIfAborted();
                // Fetch and body-stream transport failures reject with TypeError.
                // Partial fragments are discarded before the single retry.
                if (!(error instanceof TypeError)) throw error;
                if (attempt !== 0) throw new Error(`Content transport failed (${phase})`, { cause: error });
                report('retry', { detail: phase });
                await waitForRetry(controller.signal, retryDelayMS);
            }
        }
    } finally {
        clearTimeout(phaseTimer);
        clearTimeout(overallTimer);
        signal?.removeEventListener('abort', cancel);
        // Also cancel unread error bodies. On success all bytes are consumed.
        controller.abort();
    }
}
