'use strict';

const fs = require('node:fs/promises');
const path = require('node:path');

async function recordWorkflow(browser, name, run) {
    const directory = process.env.GLANCE_EDITOR_RECORDINGS;
    if (!directory) return run(browser);
    const temporary = path.join(directory, '.capture');
    await fs.mkdir(temporary, { recursive: true });
    const contexts = [];
    const recordingBrowser = {
        async newContext(options) {
            const { width, height } = options.viewport ?? { width: 1280, height: 720 };
            const scale = Math.min(1, 1152 / Math.max(width, height));
            const label = name + '-' + String(contexts.length + 1).padStart(2, '0') + '-' + width + 'x' + height;
            const context = await browser.newContext({
                ...options,
                recordVideo: {
                    dir: temporary,
                    size: { width: Math.round(width * scale / 2) * 2, height: Math.round(height * scale / 2) * 2 },
                },
            });
            const videos = [];
            context.on('page', page => videos.push(page.video()));
            const close = context.close.bind(context);
            let finished;
            context.close = () => finished ??= (async () => {
                await close();
                for (const [index, video] of videos.entries()) {
                    const suffix = index ? '-tab-' + (index + 1) : '';
                    await video.saveAs(path.join(directory, label + suffix + '.webm'));
                    await video.delete();
                }
            })();
            contexts.push(context);
            return context;
        },
    };
    try {
        await run(recordingBrowser);
    } finally {
        for (const context of contexts) await context.close();
    }
}

module.exports = { recordWorkflow };
