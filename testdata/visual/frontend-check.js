// Path: testdata/visual/frontend-check.js
// File: frontend-check.js
/**
 * Canonical browser behavior runner for Glance frontend regression checks.
 *
 * Ownership: development-only frontend regression infrastructure.
 * Responsibilities: exercise deterministic Glance browser behavior and fail
 * on objective frontend contract violations.
 * Non-goals: screenshot capture, pixel comparison, browser installation, or
 * production access.
 */

'use strict';

const { chromium } = require('playwright');
const {
  coverageOutputPath,
  startCoverage,
  collectCoverage,
  checkpointCoverage,
  writeCoverage
} = require('./frontend-coverage');

const BASE_URL = (process.env.GLANCE_VISUAL_URL || 'http://127.0.0.1:18080').replace(/\/$/, '');
const CHROME = process.env.GLANCE_VISUAL_CHROME || '/usr/bin/google-chrome';
const VIEWPORT = { width: 1600, height: 1000 };

async function openPage(page, route, coveragePath = "") {
  const url = `${BASE_URL}${route}`;
  await checkpointCoverage(page, coveragePath);
  const response = await page.goto(url, {
    waitUntil: 'domcontentloaded',
    timeout: 30000
  });

  if (!response) {
    throw new Error(`No HTTP response while loading ${url}`);
  }

  if (!response.ok()) {
    throw new Error(`HTTP ${response.status()} while loading ${url}`);
  }

  const pageElement = page.locator('#page.content-ready[aria-busy="false"]');
  await pageElement.waitFor({
    state: 'attached',
    timeout: 10000
  });

  // Visibility is deliberately earlier than optional widget initialization.
  // Interaction regression checks below require the enhancements to settle.
  await page.locator('#page[data-enhancements-ready="true"]').waitFor({ state: 'attached', timeout: 10000 });

  const footer = page.locator('footer.footer');
  if (await footer.count() && await footer.evaluate(el => getComputedStyle(el).visibility) !== 'visible') {
    throw new Error('Footer hidden after successful page-content loading');
  }

  const pageContent = page.locator('#page-content');
  await pageContent.waitFor({
    state: 'attached',
    timeout: 10000
  });

  const contentLength = await pageContent.evaluate(element => element.innerHTML.trim().length);
  if (contentLength === 0) {
    throw new Error('Canonical page content is empty after initialization');
  }
}

async function waitForControlledWidgetContent(page, widgetID, marker) {
  const url = `${BASE_URL}/api/widgets/${widgetID}/content/`;
  await page.waitForFunction(async ({ url, marker }) => {
    const response = await fetch(url);
    return response.ok && (await response.text()).includes(marker);
  }, { url, marker }, { polling: 100, timeout: 15000 });
  return url;
}


async function getStatusBarTickerState(page) {
  return page.locator(".visual-fixture-status-bar .status-bar-mode-ticker").evaluate(statusBar => {
    const track = statusBar.querySelector(".status-bar-track");
    const style = track ? getComputedStyle(track) : null;

    return {
      initialized: statusBar.dataset.tickerInitialized,
      ready: statusBar.dataset.tickerReady,
      contentWidth: style ? parseFloat(style.getPropertyValue("--status-bar-ticker-content-width")) : 0,
      containerWidth: style ? parseFloat(style.getPropertyValue("--status-bar-ticker-container-width")) : 0,
      duration: style ? parseFloat(style.getPropertyValue("--status-bar-ticker-duration")) : 0
    };
  });
}

function assertStatusBarTickerState(state, stage) {
  if (state.initialized !== "true") {
    throw new Error(`Status Bar ticker is not initialized ${stage}`);
  }

  if (state.ready !== "true") {
    throw new Error(`Status Bar ticker is not ready ${stage}`);
  }

  if (!(state.contentWidth > 0)) {
    throw new Error(`Status Bar ticker content width is invalid ${stage}: ${state.contentWidth}`);
  }

  if (!(state.containerWidth > 0)) {
    throw new Error(`Status Bar ticker container width is invalid ${stage}: ${state.containerWidth}`);
  }

  if (!(state.duration > 0)) {
    throw new Error(`Status Bar ticker duration is invalid ${stage}: ${state.duration}`);
  }
}


async function runAuthChecks(browser, coveragePath = "") {
  const context = await browser.newContext({
    viewport: VIEWPORT,
    deviceScaleFactor: 1
  });
  const page = await context.newPage();
  const browserErrors = [];

  await startCoverage(page, coveragePath);
  let authenticationRequests = 0;

  page.on("pageerror", error => {
    browserErrors.push(error.message);
  });

  await page.route("**/api/authenticate", async route => {
    authenticationRequests++;

    if (authenticationRequests === 1) {
      await route.abort("failed");
      return;
    }

    await route.continue();
  });

  try {
    const response = await page.goto(`${BASE_URL}/login`, {
      waitUntil: "domcontentloaded",
      timeout: 30000
    });

    if (!response) {
      throw new Error("No HTTP response while loading login page");
    }

    if (!response.ok()) {
      throw new Error(`HTTP ${response.status()} while loading login page`);
    }

    const username = page.locator("#username");
    const password = page.locator("#password");
    const errorMessage = page.locator("#error-message");
    const loginButton = page.locator("#login-button");

    await page.locator("#login-container").waitFor({
      state: "visible",
      timeout: 10000
    });

    await username.fill("test-user");
    await password.fill("test-password");

    if (await loginButton.isDisabled()) {
      throw new Error("Login button did not enable for valid fixture credentials");
    }

    await password.press("Enter");

    await errorMessage.waitFor({
      state: "visible",
      timeout: 10000
    });

    const errorText = (await errorMessage.textContent())?.trim();
    if (errorText !== "An error occurred, please try again") {
      throw new Error(`Unexpected login transport failure message: ${errorText}`);
    }

    if (await loginButton.isDisabled()) {
      throw new Error("Login button remained disabled after authentication transport failure");
    }

    const passwordHasFocus = await password.evaluate(
      element => document.activeElement === element
    );
    if (!passwordHasFocus) {
      throw new Error("Password input did not receive focus after authentication transport failure");
    }

    if (browserErrors.length > 0) {
      throw new Error(
        `Unexpected login browser error(s) after transport failure: ${browserErrors.join(" | ")}`
      );
    }

    // Capture the login-page module before successful authentication navigates
    // away from /login. Chromium drops that document's V8 coverage after the
    // navigation even when resetOnNavigation is disabled.
    await collectCoverage(page, coveragePath);

    await Promise.all([
      page.waitForURL(`${BASE_URL}/`, { timeout: 10000 }),
      loginButton.click()
    ]);

    if (authenticationRequests !== 2) {
      throw new Error(
        `Expected two authentication requests, observed ${authenticationRequests}`
      );
    }

    if (browserErrors.length > 0) {
      throw new Error(`Unexpected login browser error(s): ${browserErrors.join(" | ")}`);
    }

    console.log("PASS login transport failure recovery");
    console.log("PASS login same-credential retry");
    console.log("PASS no unexpected login browser errors");
    console.log("Authentication frontend checks passed.");
  } finally {
    writeCoverage(coveragePath);
    await context.close();
  }
}


async function main() {
  const browserErrors = [];
  const coveragePath = coverageOutputPath();
  let browser;

  try {
    browser = await chromium.launch({
      executablePath: CHROME,
      headless: true
    });

    if (process.argv.includes("--auth")) {
      await runAuthChecks(browser, coveragePath);
      return;
    }

    const context = await browser.newContext({
      viewport: VIEWPORT,
      deviceScaleFactor: 1
    });
    const page = await context.newPage();
    await startCoverage(page, coveragePath);

    page.on('pageerror', error => {
      browserErrors.push(error.message);
    });

    await page.addInitScript(() => {
      const instances = [];

      class ControlledEventSource {
        static CONNECTING = 0;
        static OPEN = 1;
        static CLOSED = 2;

        constructor(url) {
          this.url = url;
          this.readyState = ControlledEventSource.OPEN;
          this.listeners = new Map();
          instances.push(this);

          queueMicrotask(() => {
            this.dispatch('open', { type: 'open' });
          });
        }

        addEventListener(type, callback) {
          const callbacks = this.listeners.get(type) || [];
          callbacks.push(callback);
          this.listeners.set(type, callbacks);
        }

        close() {
          this.readyState = ControlledEventSource.CLOSED;
        }

        dispatch(type, event) {
          for (const callback of this.listeners.get(type) || []) {
            callback(event);
          }
        }
      }

      window.EventSource = ControlledEventSource;
      window.__glanceTestLiveUpdate = widgetID => {
        const source = instances.at(-1);
        if (!source || source.readyState !== ControlledEventSource.OPEN) {
          throw new Error('No open EventSource is available for the live-update regression');
        }

        source.dispatch('widget', {
          type: 'widget',
          data: String(widgetID)
        });
      };

      window.__glanceTestPageStatus = statuses => {
        const source = instances.at(-1);
        if (!source || source.readyState !== ControlledEventSource.OPEN ||
            !new URL(source.url).searchParams.has("page-status")) {
          throw new Error("Page-status subscription missing");
        }
        source.dispatch("page-status", {
          type: "page-status",
          data: JSON.stringify(statuses)
        });
      };

      window.__glanceTestLiveUpdateError = () => {
        const source = instances.at(-1);
        if (!source) {
          throw new Error('No EventSource is available for the live-update error regression');
        }

        source.dispatch('error', { type: 'error' });
      };

      window.__glanceTestDiagnosticCommand = command => {
        const source = instances.at(-1);
        if (!source || source.readyState !== ControlledEventSource.OPEN) {
          throw new Error('No open EventSource is available for the diagnostic command regression');
        }

        source.dispatch('diagnostic', {
          type: 'diagnostic',
          data: JSON.stringify(command)
        });
      };
    });

    await openPage(page, "/utilities", coveragePath);

    // Exercise the real stylesheet with a custom font on ordinary text.
    const glyphFonts = await page.evaluate(() => {
      const fixture = document.createElement('div');
      fixture.innerHTML = '<details><summary class="summary">Summary</summary></details>' +
        '<a class="visited-indicator" href="#font-test">Link</a>' +
        '<a class="visited-indicator text-truncate" href="#font-test">Truncated link</a>' +
        '<a class="bookmarks-link" href="#font-test">Bookmark</a>';
      document.body.append(fixture);
      try {
        return [
          ['.summary', '::after'],
          ['.visited-indicator:not(.text-truncate)', '::after'],
          ['.visited-indicator.text-truncate', '::before'],
          ['.bookmarks-link', '::after']
        ].map(([selector, pseudo]) => {
          const element = fixture.querySelector(selector);
          // Explicitly apply the same arbitrary font to the element so
          // the assertion cannot pass merely through stylesheet inheritance.
          const defaultGlyph = getComputedStyle(element, pseudo).fontFamily;
          element.style.fontFamily = 'Arial';
          const glyph = getComputedStyle(element, pseudo);
          return { selector, text: getComputedStyle(element).fontFamily, defaultGlyph, glyph: glyph.fontFamily, content: glyph.content };
        });
      } finally {
        fixture.remove();
      }
    });
    for (const font of glyphFonts) {
      if (!font.text.includes('Arial') || !font.defaultGlyph.includes('JetBrains Mono') ||
          !font.glyph.includes('JetBrains Mono') ||
          font.content === 'none' || font.content === 'normal') {
        throw new Error(`Custom font changed interface glyph: ${JSON.stringify(font)}`);
      }
    }
    console.log('PASS custom font preserves link and summary glyphs');

    const assertPageStatus = async degraded => {
      await page.evaluate(value => {
        window.__glanceTestPageStatus({ "layout-composition": value });
      }, degraded);

      await page.waitForFunction(value => {
        const tabs = Array.from(document.querySelectorAll(
          "[data-page-status=layout-composition]"
        ));
        return tabs.length === 2 &&
          tabs.every(tab => {
            const badge = tab.querySelector(".nav-item-status");
            return !tab.classList.contains("nav-item-current") &&
              tab.classList.contains("nav-item-degraded") === value &&
              badge && badge.hidden === !value;
          }) &&
          !document.querySelector(".nav-item-degraded:not([data-page-status])");
      }, degraded, { timeout: 10000 });
    };

    await assertPageStatus(true);

    const desktopBadge = page.locator(
      ".desktop-navigation [data-page-status=layout-composition] .nav-item-status"
    );
    await desktopBadge.waitFor({ state: "visible" });

    await page.waitForFunction(() => {
      const tab = document.querySelector(
        ".desktop-navigation [data-page-status=layout-composition]"
      );
      const probe = document.createElement("span");
      probe.style.color = "var(--color-negative)";
      tab.append(probe);
      const matches = getComputedStyle(tab).color === getComputedStyle(probe).color;
      probe.remove();
      return matches;
    });

    await assertPageStatus(false);
    await desktopBadge.waitFor({ state: "hidden" });

    await page.setViewportSize({ width: 430, height: 900 });
    await page.locator(".mobile-navigation-page-links-input").locator("xpath=..").click();

    const mobileBadge = page.locator(
      ".mobile-navigation-page-links [data-page-status=layout-composition] .nav-item-status"
    );

    await assertPageStatus(true);
    await mobileBadge.waitFor({ state: "visible" });
    await assertPageStatus(false);
    await mobileBadge.waitFor({ state: "hidden" });

    await page.locator(".mobile-navigation-page-links-input").locator("xpath=..").click();
    await page.setViewportSize(VIEWPORT);

    console.log("PASS inactive page degraded status, desktop/mobile indicators and recovery");

    await openPage(page, '/layout-composition', coveragePath);

    const statusBar = page.locator('.visual-fixture-status-bar');
    await statusBar.waitFor({ state: 'attached', timeout: 10000 });

    const wrapItemKinds = await page.locator(
      '.visual-variant-status-bar-wrap .status-bar-items:not(.status-bar-items-duplicate) > .status-bar-item'
    ).evaluateAll(items => items.slice(0, 3).map(item =>
      [...item.classList].find(name => name.startsWith('status-bar-item-'))
    ));
    const expectedWrapItemKinds = ['status-bar-item-bookmark', 'status-bar-item-clock', 'status-bar-item-link'];
    if (wrapItemKinds.join(',') !== expectedWrapItemKinds.join(',')) {
      throw new Error(`Status Bar did not follow YAML order: ${wrapItemKinds.join(', ')}`);
    }
    console.log('PASS Status Bar follows YAML order with footer positions present');

    const statusBarWidgetID = await statusBar.getAttribute('data-widget-id');
    if (!statusBarWidgetID || !/^\d+$/.test(statusBarWidgetID)) {
      throw new Error(`Status Bar fixture has invalid widget ID: ${statusBarWidgetID}`);
    }

    assertStatusBarTickerState(
      await getStatusBarTickerState(page),
      'after initial page initialization'
    );

    for (let refresh = 1; refresh <= 2; refresh++) {
      const previousStatusBar = page.locator(`.visual-fixture-status-bar[data-widget-id="${statusBarWidgetID}"]`);
      const previousHandle = await previousStatusBar.elementHandle();

      if (!previousHandle) {
        throw new Error(`Status Bar widget is missing before live refresh ${refresh}`);
      }

      await page.evaluate(widgetID => {
        window.__glanceTestLiveUpdate(widgetID);
      }, statusBarWidgetID);

      await page.waitForFunction(
        ({ widgetID, previousElement }) => {
          const current = document.querySelector(
            `.visual-fixture-status-bar[data-widget-id="${widgetID}"]`
          );
          return current !== null && current !== previousElement;
        },
        {
          widgetID: statusBarWidgetID,
          previousElement: previousHandle
        },
        { timeout: 10000 }
      );

      await page.waitForFunction(
        widgetID => {
          const ticker = document.querySelector(
            `.visual-fixture-status-bar[data-widget-id="${widgetID}"] .status-bar-mode-ticker`
          );
          return ticker?.dataset.tickerInitialized === 'true' &&
            ticker?.dataset.tickerReady === 'true';
        },
        statusBarWidgetID,
        { timeout: 10000 }
      );

      assertStatusBarTickerState(
        await getStatusBarTickerState(page),
        `after live refresh ${refresh}`
      );

      await previousHandle.dispose();
    }

    console.log('PASS Status Bar repeated live replacement lifecycle');

    let runtimeStateDiagnostic;

    const runtimeStateResponse = page.waitForResponse(response => {
      if (
        response.request().method() !== 'POST' ||
        new URL(response.url()).pathname !== '/api/frontend-diagnostics' ||
        response.status() !== 204
      ) {
        return false;
      }

      const body = response.request().postData();
      if (body === null || body === '') return false;

      try {
        runtimeStateDiagnostic = JSON.parse(body).events?.find(
          event => event.event === 'runtime_state' &&
            event.detail?.includes('command=1001')
        );
        return runtimeStateDiagnostic !== undefined;
      } catch {
        return false;
      }
    });

    await page.evaluate(() => {
      window.__glanceTestDiagnosticCommand({
        id: 1001,
        command: 'runtime_state'
      });
    });

    await runtimeStateResponse;

    if (runtimeStateDiagnostic.state !== 1) {
      throw new Error('Runtime-state diagnostic did not report an open EventSource');
    }

    if (runtimeStateDiagnostic.command_id !== 1001) {
      throw new Error('Runtime-state diagnostic did not preserve command ID');
    }
    for (const expected of [
      'command=1001',
      'visibility=visible',
      'online=true',
      'event_source=open',
      'in_flight=none',
      'pending=none'
    ]) {
      if (runtimeStateDiagnostic.detail?.includes(expected) === false) {
        throw new Error('Runtime-state diagnostic missing expected detail: ' + expected);
      }
    }

    if (
      runtimeStateDiagnostic.metrics?.in_flight !== 0 ||
      runtimeStateDiagnostic.metrics?.pending !== 0
    ) {
      throw new Error('Runtime-state diagnostic reported unexpected live-widget activity');
    }

    console.log('PASS active runtime-state diagnostic command');
    let liveUpdateErrorCount = 0;

    const captureLiveUpdateErrors = async route => {
      const body = route.request().postData();

      if (body) {
        try {
          const payload = JSON.parse(body);
          liveUpdateErrorCount += (payload.events || [])
            .filter(event => event.event === 'live_updates_error')
            .length;
        } catch {
          // The server remains responsible for validating malformed diagnostics.
        }
      }

      await route.continue();
    };

    await page.route('**/api/frontend-diagnostics', captureLiveUpdateErrors);

    const genuineErrorResponse = page.waitForResponse(response => {
      if (
        response.request().method() !== 'POST' ||
        new URL(response.url()).pathname !== '/api/frontend-diagnostics' ||
        response.status() !== 204
      ) {
        return false;
      }

      const body = response.request().postData();
      if (!body) return false;

      try {
        return JSON.parse(body).events?.some(
          event => event.event === 'live_updates_error'
        ) === true;
      } catch {
        return false;
      }
    });

    await page.evaluate(() => {
      window.__glanceTestLiveUpdateError();
    });
    await genuineErrorResponse;

    if (liveUpdateErrorCount !== 1) {
      throw new Error(
        `Genuine live-update error diagnostic count is ${liveUpdateErrorCount}, expected 1`
      );
    }

    await page.evaluate(() => {
      window.dispatchEvent(new PageTransitionEvent('pagehide', {
        persisted: true
      }));
      window.__glanceTestLiveUpdateError();
    });

    const flushBarrier = page.waitForResponse(response => {
      if (
        response.request().method() !== 'POST' ||
        new URL(response.url()).pathname !== '/api/frontend-diagnostics' ||
        response.status() !== 204
      ) {
        return false;
      }

      const body = response.request().postData();
      if (!body) return false;

      try {
        return JSON.parse(body).events?.some(
          event => event.event === 'page_show'
        ) === true;
      } catch {
        return false;
      }
    });

    await page.evaluate(() => {
      window.dispatchEvent(new PageTransitionEvent('pageshow', {
        persisted: false
      }));
    });
    await flushBarrier;

    if (liveUpdateErrorCount !== 1) {
      throw new Error(
        `Intentional live-update close produced an error diagnostic; count=${liveUpdateErrorCount}`
      );
    }

    await page.unroute('**/api/frontend-diagnostics', captureLiveUpdateErrors);

    console.log('PASS intentional live-update close does not report an error');

    const horizontalOverflow = await page.evaluate(() =>
      document.documentElement.scrollWidth - document.documentElement.clientWidth
    );
    if (horizontalOverflow > 0) {
      throw new Error(`Desktop document overflows horizontally by ${horizontalOverflow}px`);
    }

    const headerGeometry = await page.evaluate(() => {
      const header = document.querySelector('.header-container');
      const spacer = document.querySelector('.header-container-spacer');
      const pageElement = document.getElementById('page');

      if (!header || !spacer || !pageElement) {
        return null;
      }

      const headerRect = header.getBoundingClientRect();
      const spacerRect = spacer.getBoundingClientRect();
      const pageRect = pageElement.getBoundingClientRect();

      return {
        position: getComputedStyle(header).position,
        headerTop: headerRect.top,
        headerHeight: headerRect.height,
        spacerHeight: spacerRect.height,
        spacerBottom: spacerRect.bottom,
        pageTop: pageRect.top
      };
    });

    if (headerGeometry === null) {
      throw new Error('Desktop header geometry elements are missing');
    }

    if (headerGeometry.position !== 'fixed') {
      throw new Error(`Desktop header position is ${headerGeometry.position}, expected fixed`);
    }

    if (Math.abs(headerGeometry.headerHeight - headerGeometry.spacerHeight) > 1) {
      throw new Error(
        `Desktop header/spacer height mismatch: ${headerGeometry.headerHeight}px vs ${headerGeometry.spacerHeight}px`
      );
    }

    if (headerGeometry.pageTop + 1 < headerGeometry.spacerBottom) {
      throw new Error(
        `Desktop page begins above reserved header boundary: page=${headerGeometry.pageTop}px spacer=${headerGeometry.spacerBottom}px`
      );
    }

    await page.evaluate(() => window.scrollTo(0, Math.min(600, document.documentElement.scrollHeight)));
    await page.waitForFunction(() => window.scrollY > 0);

    const scrolledHeaderTop = await page.locator('.header-container').evaluate(
      element => element.getBoundingClientRect().top
    );
    if (Math.abs(scrolledHeaderTop - headerGeometry.headerTop) > 1) {
      throw new Error(
        `Desktop fixed header moved while scrolling: ${headerGeometry.headerTop}px to ${scrolledHeaderTop}px`
      );
    }

    await page.evaluate(() => window.scrollTo(0, 0));

    await page.evaluate((headerHeight) => {
      const fixture = document.createElement("div");
      fixture.dataset.frontendCheckPopoverFixture = "true";
      fixture.style.position = "absolute";
      fixture.style.left = "400px";
      fixture.style.top = `${headerHeight + 10}px`;

      const target = document.createElement("button");
      target.type = "button";
      target.textContent = "Popover viewport test";
      target.dataset.popoverType = "html";
      target.dataset.popoverPosition = "above";
      target.dataset.popoverTrigger = "click";

      const content = document.createElement("div");
      content.dataset.popoverHtml = "";
      content.innerHTML = "<div style='height: 1400px; width: 300px;'>Oversized popover content</div>";

      target.appendChild(content);
      fixture.appendChild(target);
      document.body.appendChild(fixture);

      const pageModule = document.querySelector('script[type="module"][src$="/js/page.js"]');
      if (!pageModule) {
        throw new Error("Unable to locate loaded page.js module for popover fixture");
      }

      const popoverModuleURL = new URL("./popover.js", pageModule.src).href;
      return import(popoverModuleURL).then(({ setupPopovers }) => {
        setupPopovers(fixture);
      });
    }, headerGeometry.headerHeight);

    const popoverFixture = page.locator("[data-frontend-check-popover-fixture]");
    const popoverTarget = popoverFixture.locator("button");
    const popoverContainer = page.locator(".popover-container");

    await popoverTarget.click();
    await popoverContainer.waitFor({ state: "visible" });

    let popoverGeometry = await popoverContainer.evaluate(element => {
      const rect = element.getBoundingClientRect();
      const content = element.querySelector(".popover-content");
      const contentStyle = getComputedStyle(content);

      return {
        top: rect.top,
        bottom: rect.bottom,
        viewportHeight: window.innerHeight,
        positionAbove: element.classList.contains("position-above"),
        contentClientHeight: content.clientHeight,
        contentScrollHeight: content.scrollHeight,
        contentOverflowY: contentStyle.overflowY
      };
    });

    if (popoverGeometry.positionAbove) {
      throw new Error("Top-edge popover did not fall back below its target");
    }

    if (
      popoverGeometry.top < -1 ||
      popoverGeometry.bottom > popoverGeometry.viewportHeight + 1
    ) {
      throw new Error(
        `Top-edge popover escaped viewport: top=${popoverGeometry.top}px bottom=${popoverGeometry.bottom}px viewport=${popoverGeometry.viewportHeight}px`
      );
    }

    if (
      popoverGeometry.contentOverflowY !== "auto" ||
      popoverGeometry.contentScrollHeight <= popoverGeometry.contentClientHeight
    ) {
      throw new Error(
        `Oversized popover is not internally scrollable: overflow=${popoverGeometry.contentOverflowY} client=${popoverGeometry.contentClientHeight}px scroll=${popoverGeometry.contentScrollHeight}px`
      );
    }

    await page.keyboard.press("Escape");
    await popoverContainer.waitFor({ state: "hidden" });

    await page.evaluate(() => {
      const fixture = document.querySelector("[data-frontend-check-popover-fixture]");
      const target = fixture.querySelector("button");
      fixture.style.top = `${document.documentElement.scrollHeight - target.offsetHeight - 10}px`;
      target.dataset.popoverPosition = "below";
    });

    await popoverTarget.scrollIntoViewIfNeeded();
    await popoverTarget.click();
    await popoverContainer.waitFor({ state: "visible" });

    popoverGeometry = await popoverContainer.evaluate(element => {
      const rect = element.getBoundingClientRect();
      return {
        top: rect.top,
        bottom: rect.bottom,
        viewportHeight: window.innerHeight,
        positionAbove: element.classList.contains("position-above")
      };
    });

    if (!popoverGeometry.positionAbove) {
      throw new Error("Bottom-edge popover did not flip above its target");
    }

    if (
      popoverGeometry.top < -1 ||
      popoverGeometry.bottom > popoverGeometry.viewportHeight + 1
    ) {
      throw new Error(
        `Bottom-edge popover escaped viewport: top=${popoverGeometry.top}px bottom=${popoverGeometry.bottom}px viewport=${popoverGeometry.viewportHeight}px`
      );
    }

    await page.evaluate(() => window.scrollBy(0, -100));
    await page.evaluate(() => new Promise(resolve =>
      requestAnimationFrame(() => requestAnimationFrame(resolve))
    ));

    popoverGeometry = await popoverContainer.evaluate(element => {
      const rect = element.getBoundingClientRect();
      return {
        top: rect.top,
        bottom: rect.bottom,
        viewportHeight: window.innerHeight
      };
    });

    if (
      popoverGeometry.top < -1 ||
      popoverGeometry.bottom > popoverGeometry.viewportHeight + 1
    ) {
      throw new Error(
        `Scrolled popover escaped viewport: top=${popoverGeometry.top}px bottom=${popoverGeometry.bottom}px viewport=${popoverGeometry.viewportHeight}px`
      );
    }

    await page.setViewportSize({ width: VIEWPORT.width, height: 700 });
    await page.evaluate(() => new Promise(resolve =>
      requestAnimationFrame(() => requestAnimationFrame(resolve))
    ));

    popoverGeometry = await popoverContainer.evaluate(element => {
      const rect = element.getBoundingClientRect();
      return {
        top: rect.top,
        bottom: rect.bottom,
        viewportHeight: window.innerHeight
      };
    });

    if (
      popoverGeometry.top < -1 ||
      popoverGeometry.bottom > popoverGeometry.viewportHeight + 1
    ) {
      throw new Error(
        `Resized popover escaped viewport: top=${popoverGeometry.top}px bottom=${popoverGeometry.bottom}px viewport=${popoverGeometry.viewportHeight}px`
      );
    }

    await page.setViewportSize(VIEWPORT);
    await page.keyboard.press("Escape");
    await popoverFixture.evaluate(element => element.remove());
    await page.evaluate(() => window.scrollTo(0, 0));

    console.log("PASS shared popover viewport containment");

    // Exercise the real menu with signed-in content and larger typography.
    const dashboardMenuTrigger = page.locator(".header-container .dashboard-switcher").first();
    const dashboardMenuOriginal = await dashboardMenuTrigger.evaluate(trigger => {
      const menu = trigger.querySelector(".dashboard-switcher-menu");
      const original = { html: menu.innerHTML, style: menu.style.cssText };
      menu.style.setProperty("--font-size-h4", "18px");
      const identity = document.createElement("div");
      identity.className = "dashboard-switcher-link";
      const label = document.createElement("span");
      const name = document.createElement("strong");
      name.textContent = "operator@example.test";
      const description = document.createElement("small");
      description.textContent = "Signed in with Google";
      label.append(name, document.createElement("br"), description);
      identity.append(label);
      const form = document.createElement("form");
      const logout = document.createElement("button");
      logout.type = "button";
      logout.className = "dashboard-switcher-link dashboard-switcher-action";
      logout.textContent = "Log out";
      form.append(logout);
      menu.append(identity, form);
      return original;
    });
    await dashboardMenuTrigger.click();
    await popoverContainer.waitFor({ state: "visible" });
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    const dashboardMenuOverflow = await popoverContainer.evaluate(element => {
      const content = element.querySelector(".popover-content");
      const bounds = element.getBoundingClientRect();
      return {
        horizontal: content.scrollWidth > content.clientWidth,
        vertical: content.scrollHeight > content.clientHeight,
        clientWidth: content.clientWidth, scrollWidth: content.scrollWidth,
        clientHeight: content.clientHeight, scrollHeight: content.scrollHeight,
        left: bounds.left, right: bounds.right,
        top: bounds.top, bottom: bounds.bottom,
        viewportWidth: window.innerWidth, viewportHeight: window.innerHeight
      };
    });
    if (dashboardMenuOverflow.horizontal || dashboardMenuOverflow.vertical ||
        dashboardMenuOverflow.left < -1 || dashboardMenuOverflow.right > dashboardMenuOverflow.viewportWidth + 1 ||
        dashboardMenuOverflow.top < -1 || dashboardMenuOverflow.bottom > dashboardMenuOverflow.viewportHeight + 1) {
      throw new Error(`Short dashboard menu unnecessarily scrolls or escapes viewport: ${JSON.stringify(dashboardMenuOverflow)}`);
    }
    await page.keyboard.press("Escape");
    await popoverContainer.waitFor({ state: "hidden" });
    await dashboardMenuTrigger.evaluate((trigger, original) => {
      const menu = trigger.querySelector(".dashboard-switcher-menu");
      menu.innerHTML = original.html;
      menu.style.cssText = original.style;
    }, dashboardMenuOriginal);
    console.log("PASS real dashboard menu without unnecessary scrollbars");
    for (const activation of ["Enter", "Space"]) {
      await dashboardMenuTrigger.focus();
      await page.keyboard.press(activation);
      await popoverContainer.waitFor({ state: "visible" });
      if (!(await popoverContainer.evaluate(element => element.contains(document.activeElement)))) {
        throw new Error("Keyboard-opened dashboard menu did not receive focus");
      }
      await page.keyboard.press("ArrowDown");
      await page.keyboard.press("Escape");
      await popoverContainer.waitFor({ state: "hidden" });
      if (!(await dashboardMenuTrigger.evaluate(element => element === document.activeElement))) {
        throw new Error("Dashboard menu did not restore trigger focus");
      }
    }
    console.log("PASS dashboard menu keyboard focus and Escape restoration");


    // The deterministic runtime is a dev build. Footer template tests cover
    // release metadata; this fixture exercises its real shared popover contract.
    await page.evaluate(async () => {
      const footer = document.querySelector("footer.footer");
      const trigger = document.createElement("button");
      trigger.type = "button";
      trigger.className = "footer-version";
      trigger.textContent = "v1.2.3-samcro1967.r004";
      trigger.dataset.frontendReleaseDateFixture = "true";
      trigger.dataset.popoverType = "text";
      trigger.dataset.popoverPosition = "above";
      trigger.dataset.popoverFocus = "";
      trigger.dataset.popoverHideDelay = "0";
      trigger.dataset.popoverText = "Released January 1, 2026";
      trigger.setAttribute("aria-label", `${trigger.textContent} — ${trigger.dataset.popoverText}`);
      footer.appendChild(trigger);
      const pageModule = document.querySelector('script[type="module"][src$="/js/page.js"]');
      const { setupPopovers } = await import(new URL("./popover.js", pageModule.src).href);
      setupPopovers(footer);
      setupPopovers(footer);
    });
    const releaseDateTrigger = page.locator("[data-frontend-release-date-fixture]");
    await releaseDateTrigger.evaluate(element => {
      element.scrollIntoView({ block: 'center', behavior: 'instant' });
      // The real popover dismisses on scroll. Finish positioning before hover.
      return new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
    });
    await releaseDateTrigger.hover();
    await popoverContainer.waitFor({ state: "visible" });
    if (await popoverContainer.locator(".popover-content").textContent() !== "Released January 1, 2026") {
      throw new Error("Release-date tooltip did not show its publication date on hover");
    }
    const tooltipOverflow = await popoverContainer.evaluate(element => {
      const frame = element.querySelector(".popover-frame");
      const content = element.querySelector(".popover-content");
      return {
        frameOverflowY: getComputedStyle(frame).overflowY,
        horizontal: content.scrollWidth > content.clientWidth,
        vertical: content.scrollHeight > content.clientHeight
      };
    });
    if (tooltipOverflow.frameOverflowY !== "visible" || tooltipOverflow.horizontal || tooltipOverflow.vertical) {
      throw new Error(`Short release-date tooltip has a scrolling frame or overflowing content: ${JSON.stringify(tooltipOverflow)}`);
    }
    await releaseDateTrigger.focus();
    await page.mouse.move(0, 0);
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    if (!await popoverContainer.isVisible()) {
      throw new Error("Release-date tooltip closed while its trigger retained keyboard focus");
    }
    await page.keyboard.press("Escape");
    await popoverContainer.waitFor({ state: "hidden" });
    await releaseDateTrigger.evaluate(element => element.blur());
    await releaseDateTrigger.focus();
    await popoverContainer.waitFor({ state: "visible" });
    await releaseDateTrigger.evaluate(element => element.blur());
    await popoverContainer.waitFor({ state: "hidden" });
    await releaseDateTrigger.evaluate(element => element.remove());
    await page.evaluate(() => window.scrollTo(0, 0));
    console.log("PASS footer release-date tooltip without overflow, hover, keyboard focus, Escape and blur");

    const group = page.locator('.visual-fixture-group');
    const groupTabs = group.locator('[role="tab"]');
    const groupPanels = group.locator('[role="tabpanel"]');

    if (await groupTabs.count() < 2 || await groupPanels.count() < 2) {
      throw new Error('Canonical group fixture does not contain at least two tabs and panels');
    }

    const groupScrollGeometry = await group.locator('.widget-group-header').evaluate(header => {
      const tabList = header.querySelector('.widget-header');
      const tabs = Array.from(tabList.querySelectorAll('[role="tab"]'));
      const originalWidths = tabs.map(tab => tab.style.width);

      for (const tab of tabs) {
        tab.style.width = `${header.clientWidth}px`;
      }

      const initial = {
        clientWidth: header.clientWidth,
        scrollWidth: header.scrollWidth,
        overflowX: getComputedStyle(header).overflowX
      };

      header.scrollLeft = header.scrollWidth;
      const scrollLeft = header.scrollLeft;

      tabs.forEach((tab, index) => {
        tab.style.width = originalWidths[index];
      });
      header.scrollLeft = 0;

      return { ...initial, scrollLeft };
    });

    if (
      groupScrollGeometry.overflowX !== 'auto' ||
      groupScrollGeometry.scrollWidth <= groupScrollGeometry.clientWidth ||
      groupScrollGeometry.scrollLeft <= 0
    ) {
      throw new Error(
        `Widget group tabs are not horizontally scrollable: overflow=${groupScrollGeometry.overflowX} client=${groupScrollGeometry.clientWidth}px scroll=${groupScrollGeometry.scrollWidth}px scrollLeft=${groupScrollGeometry.scrollLeft}px`
      );
    }

    console.log('PASS widget group horizontal tab scrolling');

    const firstTab = groupTabs.nth(0);
    const secondTab = groupTabs.nth(1);
    const firstPanel = groupPanels.nth(0);
    const secondPanel = groupPanels.nth(1);

    if (
      await firstTab.getAttribute('aria-selected') !== 'true' ||
      await secondTab.getAttribute('aria-selected') !== 'false' ||
      await firstPanel.getAttribute('aria-hidden') !== 'false' ||
      await secondPanel.getAttribute('aria-hidden') !== 'true'
    ) {
      throw new Error('Canonical group fixture has incorrect initial tab state');
    }

    await secondTab.click();

    if (
      await firstTab.getAttribute('aria-selected') !== 'false' ||
      await secondTab.getAttribute('aria-selected') !== 'true' ||
      await firstPanel.getAttribute('aria-hidden') !== 'true' ||
      await secondPanel.getAttribute('aria-hidden') !== 'false'
    ) {
      throw new Error('Canonical group fixture did not switch tab state correctly');
    }

    const groupTitleURL = 'https://github.com/samcro1967/glance';

    if (await secondTab.getAttribute('data-title-url') !== groupTitleURL) {
      throw new Error('Selected canonical group tab does not expose its expected title URL');
    }

    // Exercise the actual popup navigation against a deterministic response.
    // The browser context also intercepts the first request of a new page.
    const fixtureResponse = route => route.fulfill({ contentType: 'text/plain', body: 'Group title link fixture' });
    await context.route(groupTitleURL, fixtureResponse);
    try {
      const popupPromise = page.waitForEvent('popup');
      await secondTab.click();
      const groupTitlePopup = await popupPromise;
      await groupTitlePopup.waitForLoadState('domcontentloaded');
      if (groupTitlePopup.url() !== groupTitleURL ||
          await groupTitlePopup.locator('body').textContent() !== 'Group title link fixture') {
        throw new Error(`Selected group title did not load its expected popup target: ${groupTitlePopup.url()}`);
      }
      await groupTitlePopup.close();
    } finally {
      await context.unroute(groupTitleURL, fixtureResponse);
    }

    console.log('PASS selected group title URL interaction');

    // Inject only the server-owned status attribute. Exercise real initial
    // group setup and live replacement, not manually toggled title classes.
    const criticalChildID = await secondPanel.locator(':scope > .widget').getAttribute('data-widget-id');
    if (!criticalChildID || !/^\d+$/.test(criticalChildID)) {
      throw new Error('Group critical-state fixture has no valid child widget ID');
    }
    const initialGroupID = await page.locator('.visual-fixture-group').getAttribute('data-widget-id');
    const groupPageURL = `${BASE_URL}/api/pages/layout-composition/widgets/${initialGroupID}/content/`;
    const criticalChildURL = `${BASE_URL}/api/widgets/${criticalChildID}/content/`;
    let childCritical = true;
    const groupStatusResponse = async route => {
      const response = await route.fetch();
      const html = await response.text();
      const childTag = new RegExp(`<div class="widget [^"\\n]*" data-widget-id="${criticalChildID}"[^>]*>`);
      if (!childTag.test(html)) {
        throw new Error('Group critical-state fixture child missing from response');
      }
      const body = html.replace(childTag, tag => {
        const normal = tag.replace(/ data-widget-status="critical"/g, '');
        return childCritical ? normal.slice(0, -1) + ' data-widget-status="critical">' : normal;
      });
      await route.fulfill({ response, body });
    };
    const assertGroupStatus = async (critical, selected, stage) => {
      await page.waitForFunction(({ critical, selected }) => {
        const group = document.querySelector('.visual-fixture-group');
        const [healthy, target] = group.querySelectorAll('[role="tab"]');
        const probe = document.createElement('span');
        probe.style.color = 'var(--color-negative)';
        target.append(probe);
        const negative = getComputedStyle(probe).color;
        // Resolve the normal color in the same theme and interaction state.
        probe.style.color = selected
          ? 'var(--theme-group-active-color, var(--color-text-highlight))'
          : target.matches(':hover')
            ? 'var(--theme-group-hover-color, var(--theme-control-text-color, var(--color-text-base)))'
            : 'var(--theme-group-text-color, var(--theme-control-muted-color, var(--color-text-subdue)))';
        const normal = getComputedStyle(probe).color;
        probe.remove();
        return group.classList.contains('widget-group-critical') === critical &&
          target.classList.contains('widget-group-title-critical') === critical &&
          !healthy.classList.contains('widget-group-title-critical') &&
          target.getAttribute('aria-selected') === String(selected) &&
          getComputedStyle(target).color === (critical ? negative : normal) &&
          !target.getAnimations().some(animation => animation.transitionProperty === 'color') &&
          getComputedStyle(healthy).color !== negative;
      }, { critical, selected }, { timeout: 10000 });
      console.log(`PASS group critical tab ${stage}`);
    };
    let releaseInitialGroup;
    const initialGroupGate = new Promise(resolve => { releaseInitialGroup = resolve; });
    const delayedGroupResponse = async route => {
      await initialGroupGate;
      await groupStatusResponse(route);
    };
    await page.route(groupPageURL, delayedGroupResponse);
    await page.route(criticalChildURL, groupStatusResponse);
    try {
      const groupRequestStarted = page.waitForRequest(groupPageURL);
      const opening = openPage(page, '/layout-composition', coveragePath);
      await Promise.race([groupRequestStarted, opening.then(() => {
        throw new Error('Page completed without requesting the controlled group fragment');
      })]);
      const deferredNotification = page.waitForResponse(criticalChildURL);
      await page.evaluate(id => window.__glanceTestLiveUpdate(id), criticalChildID);
      releaseInitialGroup();
      await opening;
      await deferredNotification;
      console.log('PASS live update received before initial group content was replayed');
      await page.mouse.move(0, 0);
      await assertGroupStatus(true, false, 'initial hidden');
      await secondTab.hover();
      await assertGroupStatus(true, false, 'hovered hidden');
      await secondTab.click();
      await assertGroupStatus(true, true, 'selected');
      childCritical = false;
      await page.evaluate(id => window.__glanceTestLiveUpdate(id), criticalChildID);
      await assertGroupStatus(false, true, 'live recovery');
      await firstTab.click();
      childCritical = true;
      await page.evaluate(id => window.__glanceTestLiveUpdate(id), criticalChildID);
      await assertGroupStatus(true, false, 'live hidden failure');
      childCritical = false;
      await page.evaluate(id => window.__glanceTestLiveUpdate(id), criticalChildID);
      await assertGroupStatus(false, false, 'live hidden recovery');
      await secondTab.click();
    } finally {
      releaseInitialGroup();
      await page.unroute(groupPageURL, delayedGroupResponse);
      await page.unroute(criticalChildURL, groupStatusResponse);
    }

    const expandableGroup = page.locator(".visual-fixture-expandable-group");
    const expandableGroupTabs = expandableGroup.locator("[role=tab]");
    const expandableGroupPanels = expandableGroup.locator("[role=tabpanel]");
    const groupedExpandButtons = expandableGroup.locator("[data-widget-expand]");

    if (await expandableGroupTabs.count() !== 2 || await expandableGroupPanels.count() !== 2) {
      throw new Error("Expandable group fixture does not contain exactly two tabs and panels");
    }

    if (await groupedExpandButtons.count() !== 1) {
      throw new Error(
        `Expandable group rendered ${await groupedExpandButtons.count()} expand actions, want 1`
      );
    }

    const groupedExpandButton = groupedExpandButtons.first();

    if (
      await groupedExpandButton.getAttribute("data-widget-expand-title") !== "Grouped API" ||
      await groupedExpandButton.getAttribute("aria-label") !== "Expand Grouped API"
    ) {
      throw new Error("Expandable group child does not expose its own expansion identity");
    }

    const groupedWidgetID = await groupedExpandButton.getAttribute("data-widget-expand-id");
    if (!groupedWidgetID) {
      throw new Error("Expandable group child does not expose its widget ID");
    }

    // This browser uses a controlled EventSource. Wait for canonical content,
    // then drive the same child refresh notification the runtime would publish.
    const groupedWidgetURL = await waitForControlledWidgetContent(page, groupedWidgetID, 'Grouped API compact content');

    // Supply the server-owned loading marker through one real live replacement.
    // The expansion assertions below still exercise the original control.
    await page.route(groupedWidgetURL, async route => {
      const response = await route.fetch();
      const html = await response.text();
      const opening = /<div class="widget [^"\n]*" data-widget-id="\d+"[^>]*>/;
      if (!response.ok() || !opening.test(html)) {
        throw new Error('Expandable group child did not return its widget root');
      }
      const loading = html.replace(opening, tag => tag.replace(/ data-widget-state="[^"]*"/g, '').slice(0, -1) + ' data-widget-state="loading">');
      await route.fulfill({ response, body: loading });
    }, { times: 1 });
    await Promise.all([
      page.waitForResponse(groupedWidgetURL),
      page.evaluate(id => window.__glanceTestLiveUpdate(id), groupedWidgetID),
    ]);
    await expandableGroupPanels.first().locator(':scope > [data-widget-state="loading"]').waitFor({ state: 'attached' });
    await expandableGroup.locator('[data-widget-expand]:disabled').waitFor({ state: 'visible' });
    await page.evaluate(id => window.__glanceTestLiveUpdate(id), groupedWidgetID);
    await expandableGroupPanels.first().locator(':scope > [data-widget-state="loading"]').waitFor({ state: 'detached' });

    await groupedExpandButton.click();

    const groupedExpandedDialog = page.locator(".widget-expand-dialog");
    await groupedExpandedDialog.waitFor({ state: "visible", timeout: 10000 });

    if (await groupedExpandedDialog.getAttribute("aria-label") !== "Expanded Grouped API") {
      throw new Error("Grouped child expanded dialog does not use the child title");
    }

    await groupedExpandedDialog.getByText("Expanded grouped child details", {
      exact: true
    }).waitFor({ state: "visible", timeout: 10000 });
    console.log('PASS grouped expansion recovers after its controlled child loading notification');

    await groupedExpandedDialog.locator(".widget-expand-dialog-close").click();
    await groupedExpandedDialog.waitFor({ state: "detached", timeout: 10000 });

    await expandableGroupTabs.nth(1).click();

    if (
      await expandableGroupTabs.nth(0).getAttribute("aria-selected") !== "false" ||
      await expandableGroupTabs.nth(1).getAttribute("aria-selected") !== "true" ||
      await expandableGroupPanels.nth(0).getAttribute("aria-hidden") !== "true" ||
      await expandableGroupPanels.nth(1).getAttribute("aria-hidden") !== "false"
    ) {
      throw new Error("Expandable group did not preserve normal tab switching");
    }

    if (await expandableGroup.locator("[data-widget-expand]").count() !== 1) {
      throw new Error("Non-expandable grouped sibling unexpectedly exposed an expand action");
    }

    console.log("PASS grouped child expanded view routing");
    console.log("PASS grouped child expanded view lifecycle");
    console.log("PASS grouped child tab interaction");

    const assertThemePickerAccessibility = async (expectedTheme) => {
      const state = await page.evaluate(() => {
        const presets = Array.from(
          document.querySelectorAll(".theme-choices .theme-preset")
        ).map(preset => ({
          key: preset.dataset.key,
          current: preset.classList.contains("current"),
          pressed: preset.getAttribute("aria-pressed")
        }));

        return {
          presets,
          previews: Array.from(
            document.querySelectorAll(".current-theme-preview .theme-preset")
          ).map(preview => ({
            pressed: preview.getAttribute("aria-pressed"),
            label: preview.getAttribute("aria-label")
          }))
        };
      });

      if (state.presets.length === 0) {
        throw new Error("No selectable theme presets found");
      }

      const keys = [...new Set(state.presets.map(preset => preset.key))];

      for (const key of keys) {
        const matching = state.presets.filter(preset => preset.key === key);

        if (matching.length !== 2) {
          throw new Error(
            `Expected desktop and mobile copies of ${key}: ${JSON.stringify(matching)}`
          );
        }
      }

      for (const preset of state.presets) {
        const isActive = preset.key === expectedTheme;
        const expectedPressed = isActive ? "true" : "false";

        if (preset.pressed !== expectedPressed || preset.current !== isActive) {
          throw new Error(
            `Theme accessibility mismatch: ${JSON.stringify(preset)}`
          );
        }
      }

      if (state.previews.length === 0) {
        throw new Error("No current-theme preview buttons found");
      }

      for (const preview of state.previews) {
        if (preview.pressed !== null) {
          throw new Error(
            `Theme preview incorrectly exposes aria-pressed: ${JSON.stringify(preview)}`
          );
        }
      }
    };

    const initialTheme = await page.locator('html').getAttribute('data-theme');
    await assertThemePickerAccessibility(initialTheme);

    const desktopThemePreset = page.locator(
      '.header-container .theme-choices .theme-preset:not(.current)'
    ).first();

    if (await desktopThemePreset.count() !== 1) {
      throw new Error('No non-current desktop theme preset is available');
    }

    const targetTheme = await desktopThemePreset.getAttribute('data-key');
    if (!targetTheme || targetTheme === initialTheme) {
      throw new Error(`Invalid target theme preset: ${targetTheme}`);
    }

    const themePicker = page.locator('.header-container .theme-picker');

    const assertThemePopoverScrollbars = async () => {
      const state = await page.locator("#glance-popover .popover-content").evaluate(element => ({
        hidden: element.classList.contains("hide-scrollbars"),
        scrollbarWidth: getComputedStyle(element).scrollbarWidth,
        overflowY: getComputedStyle(element).overflowY,
        presetCount: element.querySelectorAll(".theme-choices .theme-preset").length
      }));

      if (!state.hidden ||
          state.scrollbarWidth !== "none" ||
          state.overflowY !== "auto" ||
          state.presetCount === 0) {
        throw new Error(`Theme picker scrollbar contract failed: ${JSON.stringify(state)}`);
      }
    };

    await themePicker.hover();
    await page.waitForFunction(() =>
      document.querySelector('.header-container .theme-picker')?.classList.contains('popover-active')
    );

    await assertThemePopoverScrollbars();
    console.log("PASS theme picker hidden scrollbars with scrolling preserved");

    const visibleThemePreset = page.locator(
      `.theme-choices .theme-preset[data-key="${targetTheme}"]:visible`
    ).first();
    await visibleThemePreset.waitFor({ state: 'visible' });

    const themeResponsePromise = page.waitForResponse(response =>
      response.request().method() === 'POST' &&
      new URL(response.url()).pathname === `/api/set-theme/${targetTheme}`
    );

    await visibleThemePreset.click();

    const themeResponse = await themeResponsePromise;
    if (!themeResponse.ok()) {
      throw new Error(
        `Theme change request failed: ${themeResponse.status()} ${themeResponse.statusText()}`
      );
    }

    await page.waitForFunction(
      theme => document.documentElement.dataset.theme === theme,
      targetTheme
    );

    const changedTheme = await page.locator('html').getAttribute('data-theme');
    const changedScheme = await page.locator('html').getAttribute('data-scheme');
    const currentTargetPresets = page.locator(
      `.theme-choices .theme-preset.current[data-key="${targetTheme}"]`
    );

    if (changedTheme !== targetTheme) {
      throw new Error(`Theme state did not change: ${initialTheme} -> ${changedTheme}`);
    }

    if (!changedScheme) {
      throw new Error(`Theme scheme state is missing after change to ${changedTheme}`);
    }

    if (await currentTargetPresets.count() < 1) {
      throw new Error(`Theme picker did not mark ${targetTheme} as current`);
    }

    await assertThemePickerAccessibility(targetTheme);
    await page.keyboard.press("Escape");
    await page.locator("#glance-popover").waitFor({ state: "hidden" });

    const themePopoverCleanup = await page.locator("#glance-popover .popover-content").evaluate(element => ({
      hidden: element.classList.contains("hide-scrollbars"),
      scrollbarWidth: getComputedStyle(element).scrollbarWidth
    }));

    if (themePopoverCleanup.hidden || themePopoverCleanup.scrollbarWidth === "none") {
      throw new Error(`Theme picker scrollbar cleanup failed: ${JSON.stringify(themePopoverCleanup)}`);
    }

    console.log("PASS theme picker scrollbar cleanup");
    console.log("PASS theme picker accessibility state synchronization");

    const specialTheme = "Ocean #1? / 50%";
    const specialThemePath = `/api/set-theme/${encodeURIComponent(specialTheme)}`;

    const selectThemePreset = async key => {
      await themePicker.hover();
      const preset = page.locator(
        `.theme-choices .theme-preset[data-key="${key}"]:visible`
      ).first();
      await preset.waitFor({ state: "visible", timeout: 10000 });
      await preset.click({ timeout: 10000 });
    };

    const assertFailedThemeChange = async failureType => {
      const matcher = url => url.pathname.startsWith("/api/set-theme/");
      let attemptedURL;

      const failRequest = async route => {
        attemptedURL = route.request().url();
        if (failureType === "network") {
          await route.abort("failed");
        } else {
          await route.fulfill({
            status: 500,
            body: "Simulated theme service failure"
          });
        }
      };

      await page.route(matcher, failRequest);
      try {
        await Promise.all([
          page.waitForEvent("dialog", { timeout: 10000 }).then(async dialog => {
            const message = dialog.message();
            await dialog.dismiss();
            if (!message.startsWith("Failed to set theme")) {
              throw new Error(`Unexpected theme failure dialog: ${message}`);
            }
          }),
          selectThemePreset(specialTheme)
        ]);
      } finally {
        await page.unroute(matcher, failRequest);
      }

      if (!attemptedURL || new URL(attemptedURL).pathname !== specialThemePath) {
        throw new Error(`Theme key was not correctly encoded: ${attemptedURL}`);
      }

      if (await page.locator("html").getAttribute("data-theme") !== targetTheme) {
        throw new Error(`Theme changed despite ${failureType} failure`);
      }

      await assertThemePickerAccessibility(targetTheme);
      console.log(`PASS theme picker preserves selected theme after ${failureType} failure`);
    };

    await assertFailedThemeChange("HTTP");
    await assertFailedThemeChange("network");

    const specialThemeResponsePromise = page.waitForResponse(response =>
      response.request().method() === "POST" &&
      new URL(response.url()).pathname === specialThemePath,
      { timeout: 10000 }
    );

    await selectThemePreset(specialTheme);

    const specialThemeResponse = await specialThemeResponsePromise;
    if (!specialThemeResponse.ok()) {
      throw new Error(`Special-character theme failed: ${specialThemeResponse.status()}`);
    }

    await page.waitForFunction(
      key => document.documentElement.dataset.theme === key,
      specialTheme,
      { timeout: 10000 }
    );
    await assertThemePickerAccessibility(specialTheme);

    console.log("PASS theme picker recovers after HTTP and network failures");
    console.log("PASS theme picker encodes special-character preset keys");

    await openPage(page, "/themes/theme-components", coveragePath);
    if (await page.locator("html").getAttribute("data-theme") !== specialTheme) {
      throw new Error("Special-character theme did not persist across navigation");
    }
    await assertThemePickerAccessibility(specialTheme);
    console.log("PASS special-character theme persistence");

    await selectThemePreset(targetTheme);
    await page.waitForFunction(
      key => document.documentElement.dataset.theme === key,
      targetTheme,
      { timeout: 10000 }
    );
    await assertThemePickerAccessibility(targetTheme);


    await openPage(page, '/themes/theme-components', coveragePath);
    const themedWidget = page.locator('.widget').filter({
      has: page.getByRole('heading', { name: 'Typography', exact: true })
    });
    const themedCard = page.locator('.visual-fixture-theme-components .glance-card').first();
    await themedCard.waitFor({ state: 'visible' });
    await themedWidget.getByRole('heading', { name: 'Typography hierarchy', exact: true }).waitFor({ state: 'visible' });
    if (await themedWidget.locator('.widget-error-header').count() !== 0) {
      throw new Error('Inline Markdown unexpectedly attempted a scheduled file refresh');
    }
    console.log('PASS inline Markdown stays static with a configured cron schedule');

    const themeSemanticContract = await themedWidget.evaluate(widget => {
      const root = document.documentElement;
      const header = document.querySelector('.header-container');
      const widgetSurface = widget.querySelector(':scope > .widget-content:not(.widget-content-frameless)');
      const widgetHeader = widget.querySelector(':scope > .widget-header');
      const widgetTitle = widgetHeader?.querySelector('h2');
      const card = document.querySelector('.visual-fixture-theme-components .glance-card');
      const selectedTab = document.querySelector('.widget-group-header .glance-tab[aria-selected="true"]');

      if (!header || !widgetSurface || !widgetHeader || !widgetTitle || !card || !selectedTab) {
        return null;
      }

      const rootStyle = getComputedStyle(root);

      return {
        pageBackgroundPosition: getComputedStyle(document.getElementById('page')).backgroundPosition,
        widgetHeaderBackground: getComputedStyle(widgetHeader).backgroundColor,
        widgetHeaderBorder: getComputedStyle(widgetHeader).outlineColor,
        selectedTabBorder: getComputedStyle(selectedTab).borderColor,
        headerShadowVariable: rootStyle.getPropertyValue('--theme-header-shadow').trim(),
        widgetShadowVariable: rootStyle.getPropertyValue('--theme-widget-shadow').trim(),
        widgetHeaderFontSizeVariable:
          rootStyle.getPropertyValue('--theme-widget-header-font-size').trim(),
        cardShadowVariable: rootStyle.getPropertyValue('--theme-card-shadow').trim(),
        headerShadow: getComputedStyle(header).boxShadow,
        widgetShadow: getComputedStyle(widgetSurface).boxShadow,
        widgetHeaderFontSize: getComputedStyle(widgetHeader).fontSize,
        widgetTitleFontSize: getComputedStyle(widgetTitle).fontSize,
        cardShadow: getComputedStyle(card).boxShadow
      };
    });

    if (themeSemanticContract === null) {
      throw new Error('Theme semantic fixture elements are missing');
    }

    if (themeSemanticContract.pageBackgroundPosition !== '100% 100%') {
      throw new Error(`Theme background position should be bottom right: ${themeSemanticContract.pageBackgroundPosition}`);
    }
    console.log('PASS theme corner background position');

    if (
      themeSemanticContract.widgetHeaderBackground !== 'rgb(51, 51, 51)' ||
      themeSemanticContract.widgetHeaderBorder !== 'rgb(153, 153, 153)' ||
      themeSemanticContract.selectedTabBorder !== 'rgb(102, 102, 102)'
    ) {
      throw new Error(`Theme header or group colors are incorrect: ${JSON.stringify(themeSemanticContract)}`);
    }
    console.log('PASS theme header background, header border, and selected group tab border');

    if (
      themeSemanticContract.headerShadowVariable !== 'none' ||
      themeSemanticContract.widgetShadowVariable !== 'none' ||
      themeSemanticContract.cardShadowVariable !== 'none'
    ) {
      throw new Error(
        `Theme shadow variables are incorrect: header=${themeSemanticContract.headerShadowVariable} widget=${themeSemanticContract.widgetShadowVariable} card=${themeSemanticContract.cardShadowVariable}`
      );
    }

    if (themeSemanticContract.widgetHeaderFontSizeVariable !== '1.2rem') {
      throw new Error(
        `Widget-header theme font-size variable is incorrect: ${themeSemanticContract.widgetHeaderFontSizeVariable}`
      );
    }

    if (
      themeSemanticContract.headerShadow !== 'none' ||
      themeSemanticContract.widgetShadow !== 'none' ||
      themeSemanticContract.cardShadow !== 'none'
    ) {
      throw new Error(
        `Theme shadows are not respected: header=${themeSemanticContract.headerShadow} widget=${themeSemanticContract.widgetShadow} card=${themeSemanticContract.cardShadow}`
      );
    }

    if (
      themeSemanticContract.widgetTitleFontSize !==
      themeSemanticContract.widgetHeaderFontSize
    ) {
      throw new Error(
        `Widget title does not inherit widget-header theme size: title=${themeSemanticContract.widgetTitleFontSize} header=${themeSemanticContract.widgetHeaderFontSize}`
      );
    }

    const themedWidgetSurface = themedWidget.locator(':scope > .widget-content:not(.widget-content-frameless)');
    await themedWidgetSurface.hover();

    const widgetHoverShadow = await themedWidgetSurface.evaluate(
      element => getComputedStyle(element).boxShadow
    );

    if (widgetHoverShadow !== 'none') {
      throw new Error(
        `Widget hover overrides configured theme shadow: ${widgetHoverShadow}`
      );
    }

    await themedCard.hover();

    const cardHoverShadow = await themedCard.evaluate(
      element => getComputedStyle(element).boxShadow
    );

    if (cardHoverShadow !== 'none') {
      throw new Error(
        `Card hover overrides configured theme shadow: ${cardHoverShadow}`
      );
    }

    console.log('PASS theme semantic styling contract');

    const themeCookies = await context.cookies(BASE_URL);
    const selectedThemeCookie = themeCookies.find(cookie => cookie.name === 'theme');

    async function assertCrossSchemePageTheme(
      route,
      baseTheme,
      expectedScheme,
      expectedHeadingColor,
      expectedWidgetHeaderColor
    ) {
      await context.addCookies([{
        name: 'theme',
        value: baseTheme,
        url: BASE_URL
      }]);

      await openPage(page, route, coveragePath);

      const themeState = await page.evaluate(() => {
        const rootStyle = getComputedStyle(document.documentElement);
        const widgetHeading = document.querySelector('.widget-header > h2');

        if (!widgetHeading) {
          return null;
        }

        return {
          scheme: document.documentElement.dataset.scheme,
          headingColor: rootStyle.getPropertyValue('--theme-heading-text-color').trim(),
          widgetHeaderColor: rootStyle.getPropertyValue('--theme-widget-header-text-color').trim(),
          computedWidgetHeadingColor: getComputedStyle(widgetHeading).color,
          computedWidgetHeaderColor: getComputedStyle(widgetHeading.parentElement).color
        };
      });

      if (themeState === null) {
        throw new Error(`Cross-scheme theme page ${route} has no widget heading`);
      }

      if (themeState.scheme !== expectedScheme) {
        throw new Error(
          `Cross-scheme theme page ${route} resolved scheme=${themeState.scheme}, want ${expectedScheme}`
        );
      }

      if (themeState.headingColor !== expectedHeadingColor) {
        throw new Error(
          `Cross-scheme theme page ${route} heading semantic=${themeState.headingColor}, want ${expectedHeadingColor}`
        );
      }

      if (themeState.widgetHeaderColor !== expectedWidgetHeaderColor) {
        throw new Error(
          `Cross-scheme theme page ${route} widget-header semantic=${themeState.widgetHeaderColor}, want ${expectedWidgetHeaderColor}`
        );
      }

      const expectedComputedWidgetHeaderColor = await page.evaluate(color => {
        const probe = document.createElement('span');
        probe.style.color = color;
        document.body.appendChild(probe);
        const computed = getComputedStyle(probe).color;
        probe.remove();
        return computed;
      }, expectedWidgetHeaderColor);

      if (
        themeState.computedWidgetHeadingColor !== expectedComputedWidgetHeaderColor ||
        themeState.computedWidgetHeaderColor !== expectedComputedWidgetHeaderColor
      ) {
        throw new Error(
          `Cross-scheme theme page ${route} widget heading does not consume its semantic color: ` +
          `heading=${themeState.computedWidgetHeadingColor} ` +
          `header=${themeState.computedWidgetHeaderColor} ` +
          `want=${expectedComputedWidgetHeaderColor}`
        );
      }
    }

    try {
      await assertCrossSchemePageTheme(
        '/themes/theme-light-page',
        'glance-dark',
        'light',
        'hsl(220.0, 20.0%, 12.0%)',
        'hsl(220.0, 18.0%, 14.0%)'
      );

      await assertCrossSchemePageTheme(
        '/themes/theme-dark-page',
        'glance-light',
        'dark',
        'hsl(220.0, 20.0%, 96.0%)',
        'hsl(220.0, 18.0%, 93.0%)'
      );
    } finally {
      if (selectedThemeCookie) {
        await context.addCookies([selectedThemeCookie]);
      } else {
        await context.clearCookies({ name: 'theme' });
      }
    }

    console.log('PASS cross-scheme page theme semantics');

    const utilitiesContentURL = `${BASE_URL}/api/pages/utilities/widgets/*/content/`;

    await page.route(utilitiesContentURL, async route => {
      const response = await route.fetch();
      const body = await response.text();
      const pattern = /(<script type="application\/json" data-unit-converter-catalog>)[\s\S]*?(<\/script>)/;
      const matches = body.match(pattern);

      if (!matches) {
        await route.fulfill({ response, body });
        return;
      }

      const corruptedBody = body.replace(pattern, `$1{invalid-json$2`);
      await route.fulfill({
        response,
        body: corruptedBody
      });
    });

    let unitConverterDiagnostic;

    const diagnosticResponsePromise = page.waitForResponse(response => {
      if (
        response.request().method() !== 'POST' ||
        new URL(response.url()).pathname !== '/api/frontend-diagnostics' ||
        response.status() !== 204
      ) {
        return false;
      }

      const body = response.request().postData();
      if (!body) return false;

      try {
        const batch = JSON.parse(body);
        unitConverterDiagnostic = batch.events?.find(
          event => event.event === 'unit_converter_catalog_parse_error'
        );
        return unitConverterDiagnostic !== undefined;
      } catch {
        return false;
      }
    });

    await openPage(page, '/utilities', coveragePath);
    await diagnosticResponsePromise;
    await page.unroute(utilitiesContentURL);

    if (!unitConverterDiagnostic) {
      throw new Error('Unit converter parse failure did not reach frontend diagnostics');
    }

    if (!unitConverterDiagnostic.detail) {
      throw new Error('Unit converter parse diagnostic is missing error detail');
    }

    await page.evaluate(() => {
      localStorage.removeItem('todo-visual-qa-todo');
    });

    await openPage(page, '/utilities', coveragePath);

    const calculator = page.locator('.visual-fixture-calculator');
    await calculator.locator('[data-calculator-digit="7"]').click();
    await calculator.locator('[data-calculator-operator="*"]').click();
    await calculator.locator('[data-calculator-digit="6"]').click();
    await calculator.locator('[data-calculator-action="equals"]').click();

    const calculatorResult = (
      await calculator.locator('[data-calculator-result]').textContent()
    )?.trim();

    if (calculatorResult !== '42') {
      throw new Error(
        `Calculator interaction produced ${calculatorResult}, want 42`
      );
    }

    const minesweeper = page.locator('.visual-fixture-minesweeper');
    const minesweeperCells = minesweeper.locator('.minesweeper-cell');
    if (await minesweeperCells.count() !== 81) {
      throw new Error('Minesweeper beginner board did not render 81 cells');
    }

    await minesweeperCells.nth(80).click({ button: 'right' });
    if (!(await minesweeperCells.nth(80).evaluate(element =>
      element.classList.contains('is-flagged')
    ))) {
      throw new Error('Minesweeper right-click did not flag a cell');
    }
    if ((await minesweeper.locator('[data-minesweeper-mines]').textContent())?.trim() !== '009') {
      throw new Error('Minesweeper mine counter did not update after flagging');
    }

    await minesweeperCells.nth(80).click({ button: 'right' });

    await minesweeperCells.nth(79).dispatchEvent('pointerdown', { pointerType: 'touch' });
    await page.waitForTimeout(550);
    await minesweeperCells.nth(79).dispatchEvent('pointerup', { pointerType: 'touch' });
    if (!(await minesweeperCells.nth(79).evaluate(element =>
      element.classList.contains('is-flagged')
    ))) {
      throw new Error('Minesweeper long-press did not flag a cell');
    }
    await minesweeperCells.nth(79).click({ button: 'right' });
    if (await minesweeperCells.nth(79).evaluate(element =>
      element.classList.contains('is-flagged')
    )) {
      throw new Error('Minesweeper right-click did not unflag a cell');
    }

    await minesweeperCells.nth(0).click();
    if ((await minesweeper.locator('[data-minesweeper-status]').textContent())?.trim() === 'Game over') {
      throw new Error('Minesweeper first reveal was not safe');
    }

    await minesweeper.locator('[data-minesweeper-difficulty]').selectOption('intermediate');
    if (await minesweeper.locator('.minesweeper-cell').count() !== 256) {
      throw new Error('Minesweeper intermediate board did not render 256 cells');
    }

    await minesweeper.locator('[data-widget-expand]').click();
    const expandedMinesweeper = page.locator('.widget-expand-dialog .minesweeper');
    await expandedMinesweeper.waitFor({ state: 'visible', timeout: 10000 });
    await expandedMinesweeper.locator('[data-minesweeper-difficulty]').selectOption('expert');
    if (await expandedMinesweeper.locator('.minesweeper-cell').count() !== 480) {
      throw new Error('Minesweeper expanded expert board did not render 480 cells');
    }
    const expandedBoardFits = await expandedMinesweeper.locator('.minesweeper-board-scroll').evaluate(element =>
      element.scrollWidth <= element.clientWidth + 1
    );
    if (!expandedBoardFits) {
      throw new Error('Minesweeper expanded expert board requires horizontal scrolling');
    }
    await page.locator('.widget-expand-dialog-close').click();

    const sudoku = page.locator('.visual-fixture-sudoku');
    const sudokuCells = sudoku.locator('.sudoku-cell');
    if (await sudokuCells.count() !== 81) {
      throw new Error('Sudoku board did not render 81 cells');
    }

    const editableSudokuCell = sudoku.locator('.sudoku-cell:not(.is-given)').first();
    await editableSudokuCell.click();

    let acceptedSudokuValue = null;
    let rejectedSudokuValue = null;
    for (let value = 1; value <= 9; value++) {
      await sudoku.locator(`[data-sudoku-number="${value}"]`).click();
      const entered = (await editableSudokuCell.textContent())?.trim();

      if (entered === String(value)) {
        acceptedSudokuValue = value;
        await editableSudokuCell.press('Backspace');
        continue;
      }

      if (entered !== '') {
        throw new Error(`Sudoku incorrect value ${value} changed the board to ${entered}`);
      }

      if (!(await editableSudokuCell.evaluate(cell => cell.classList.contains('is-invalid')))) {
        throw new Error(`Sudoku incorrect value ${value} did not show invalid feedback`);
      }

      rejectedSudokuValue = value;
    }

    if (acceptedSudokuValue === null) {
      throw new Error('Sudoku did not accept the correct value for an editable cell');
    }
    if (rejectedSudokuValue === null) {
      throw new Error('Sudoku test did not exercise incorrect-value rejection');
    }

    await sudoku.locator(`[data-sudoku-number="${acceptedSudokuValue}"]`).click();
    if ((await editableSudokuCell.textContent())?.trim() !== String(acceptedSudokuValue)) {
      throw new Error('Sudoku did not restore the accepted value');
    }
    if (await editableSudokuCell.evaluate(cell => cell.classList.contains('is-invalid'))) {
      throw new Error('Sudoku invalid feedback remained after a correct entry');
    }

    await editableSudokuCell.press('Backspace');
    if ((await editableSudokuCell.textContent())?.trim() !== '') {
      throw new Error('Sudoku keyboard clear did not clear the accepted value');
    }

    await sudoku.locator('[data-sudoku-difficulty]').selectOption('medium');
    if (await sudoku.locator('.sudoku-cell').count() !== 81) {
      throw new Error('Sudoku medium puzzle did not render 81 cells');
    }

    await sudoku.locator('[data-widget-expand]').click();
    const expandedSudoku = page.locator('.widget-expand-dialog .sudoku');
    await expandedSudoku.waitFor({ state: 'visible', timeout: 10000 });
    await expandedSudoku.locator('[data-sudoku-difficulty]').selectOption('hard');
    if (await expandedSudoku.locator('.sudoku-cell').count() !== 81) {
      throw new Error('Sudoku expanded hard puzzle did not render 81 cells');
    }
    await page.locator('.widget-expand-dialog-close').click();

    const converter = page.locator('.visual-fixture-unit-converter');
    const converterCategory = converter.locator(
      '[data-unit-converter-category]'
    );
    const converterFrom = converter.locator('[data-unit-converter-from]');
    const converterTo = converter.locator('[data-unit-converter-to]');
    const converterValue = converter.locator(
      '[data-unit-converter-value]'
    );
    const converterResult = converter.locator(
      '[data-unit-converter-result]'
    );

    await converterCategory.selectOption('temperature');
    await converterFrom.selectOption('F');
    await converterTo.selectOption('C');
    await converterValue.fill('32');
    await converterValue.dispatchEvent('input');

    const convertedTemperature = (await converterResult.textContent())?.trim();

    if (convertedTemperature !== '0 °C') {
      throw new Error(
        `Unit Converter produced ${convertedTemperature}, want 0 °C`
      );
    }

    const todo = page.locator('.visual-fixture-to-do');
    const todoInput = todo.locator('.todo-input textarea');
    await todoInput.fill('Frontend regression task');
    await todoInput.press('Enter');

    await page.waitForFunction(() => {
      const tasks = JSON.parse(localStorage.getItem("todo-visual-qa-todo") || "[]");
      return tasks.length === 1 && tasks[0].text === "Frontend regression task";
    }, null, { polling: 100, timeout: 10000 });

    const persistedTodo = await page.evaluate(() =>
      JSON.parse(localStorage.getItem('todo-visual-qa-todo') || '[]')
    );

    if (
      persistedTodo.length !== 1 ||
      persistedTodo[0].text !== 'Frontend regression task'
    ) {
      throw new Error(
        `To-do interaction did not persist expected item: ${JSON.stringify(persistedTodo)}`
      );
    }

    console.log('PASS calculator interaction');
    console.log('PASS minesweeper interaction');
    console.log('PASS sudoku interaction');
    console.log('PASS unit converter interaction');
    console.log('PASS to-do persistence interaction');
    await require("./todo-browser.js").run(browser, new URL(page.url()).origin);


    await page.evaluate(() => {
      localStorage.removeItem('timer-visual-qa-timer');
    });

    await openPage(page, '/date-time-weather', coveragePath);

    // The controlled EventSource does not deliver the running instance's
    // initial Calendar notification. Deliver it after the required fixture
    // event is present in the canonical widget response.
    const calendarEventTitle = 'Multi-day timed regression';
    const calendarWidgetID = await page.locator('.visual-fixture-calendar').getAttribute('data-widget-id');
    if (!calendarWidgetID || !/^\d+$/.test(calendarWidgetID)) {
      throw new Error('Calendar fixture has no valid widget ID');
    }
    const calendarWidgetURL = await waitForControlledWidgetContent(page, calendarWidgetID, calendarEventTitle);
    const [calendarResponse] = await Promise.all([
      page.waitForResponse(calendarWidgetURL),
      page.evaluate(id => window.__glanceTestLiveUpdate(id), calendarWidgetID),
    ]);
    if (!calendarResponse.ok() || !(await calendarResponse.text()).includes(calendarEventTitle)) {
      throw new Error('Calendar live replacement did not receive the required fixture event');
    }
    const calendar = page.locator('.visual-fixture-calendar .calendar[data-calendar-displayed-month]');
    await calendar.waitFor({ state: 'visible', timeout: 10000 });

    const stopwatch = page.locator('.visual-fixture-stopwatch');
    const stopwatchDisplay = stopwatch.locator('[data-stopwatch-display]');
    await stopwatch.locator('[data-stopwatch-toggle]').click();
    await page.waitForTimeout(1100);
    await stopwatch.locator('[data-stopwatch-lap]').click();
    await stopwatch.locator('[data-stopwatch-toggle]').click();

    const stopwatchElapsed = (await stopwatchDisplay.textContent())?.trim();
    if (!stopwatchElapsed || stopwatchElapsed === '0:00:00') {
      throw new Error(`Stopwatch did not advance: ${stopwatchElapsed}`);
    }

    const stopwatchLaps = stopwatch.locator('.stopwatch-lap');
    if (await stopwatchLaps.count() !== 1) {
      throw new Error('Stopwatch did not record exactly one lap');
    }

    await stopwatch.locator('[data-stopwatch-reset]').click();
    if ((await stopwatchDisplay.textContent())?.trim() !== '0:00:00') {
      throw new Error('Stopwatch reset did not clear elapsed time');
    }
    if (await stopwatchLaps.count() !== 0) {
      throw new Error('Stopwatch reset did not clear laps');
    }

    const timer = page.locator('.visual-fixture-timer');
    await timer.locator('.timer-add').click();

    await timer.locator('.timer-form-name').fill('Frontend regression timer');
    await timer.locator('.timer-form-date').fill('2099-12-31');
    await timer.locator('.timer-form-time').fill('23:59');
    await timer.locator('.timer-form-save').click();

    const timerItem = timer.locator('.timer-item', {
      hasText: 'Frontend regression timer'
    });
    await timerItem.waitFor({ state: 'visible', timeout: 10000 });

    const timerCountdown = (
      await timerItem.locator('[data-timer-countdown]').textContent()
    )?.trim();

    if (!timerCountdown) {
      throw new Error('Timer interaction did not render a countdown');
    }

    const persistedTimers = await page.evaluate(() =>
      JSON.parse(localStorage.getItem('timer-visual-qa-timer') || '[]')
    );

    if (
      persistedTimers.length !== 1 ||
      persistedTimers[0].title !== 'Frontend regression timer' ||
      persistedTimers[0].date !== '2099-12-31' ||
      persistedTimers[0].time !== '23:59'
    ) {
      throw new Error(
        `Timer interaction did not persist expected item: ${JSON.stringify(persistedTimers)}`
      );
    }

    const initialCalendarMonth = await calendar.getAttribute(
      'data-calendar-displayed-month'
    );

    if (!initialCalendarMonth) {
      throw new Error('Calendar did not expose its initial displayed month');
    }

    await calendar.locator('button[aria-label="Next month"]').click();

    const advancedCalendarMonth = await calendar.getAttribute(
      'data-calendar-displayed-month'
    );

    if (
      !advancedCalendarMonth ||
      advancedCalendarMonth === initialCalendarMonth
    ) {
      throw new Error(
        `Calendar did not advance from ${initialCalendarMonth}: ${advancedCalendarMonth}`
      );
    }

    const undoCalendarButton = calendar.locator(
      'button[aria-label="Back to today"]'
    );
    await undoCalendarButton.waitFor({ state: 'visible', timeout: 10000 });
    await undoCalendarButton.click();

    const restoredCalendarMonth = await calendar.getAttribute(
      'data-calendar-displayed-month'
    );

    if (restoredCalendarMonth !== initialCalendarMonth) {
      throw new Error(
        `Calendar did not return to ${initialCalendarMonth}: ${restoredCalendarMonth}`
      );
    }

    const fixtureCalendarText = require("fs").readFileSync(
      "testdata/visual/generated-calendar.ics",
      "utf8"
    );

    const fixtureEventBlock = fixtureCalendarText
      .split("BEGIN:VEVENT")
      .find(block => block.includes(`SUMMARY:${calendarEventTitle}`));

    if (!fixtureEventBlock) {
      throw new Error("Multi-day timed regression fixture event is missing");
    }

    const fixtureStartMatch = fixtureEventBlock.match(
      /^DTSTART:(\d{8})T/m
    );
    const fixtureEndMatch = fixtureEventBlock.match(
      /^DTEND:(\d{8})T/m
    );

    if (!fixtureStartMatch || !fixtureEndMatch) {
      throw new Error("Multi-day timed regression fixture dates are invalid");
    }

    const formatFixtureDate = value =>
      `${value.slice(0, 4)}-${value.slice(4, 6)}-${value.slice(6, 8)}`;

    const fixtureStartDate = formatFixtureDate(fixtureStartMatch[1]);
    const fixtureEndDate = formatFixtureDate(fixtureEndMatch[1]);
    const fixtureCalendarMonth = fixtureStartDate.slice(0, 7);

    const previousCalendarButton = calendar.locator(
      'button[aria-label="Previous month"]'
    );
    const nextCalendarButton = calendar.locator(
      'button[aria-label="Next month"]'
    );

    for (let attempts = 0; attempts < 120; attempts++) {
      const displayedMonth = await calendar.getAttribute(
        'data-calendar-displayed-month'
      );

      if (displayedMonth === fixtureCalendarMonth) {
        break;
      }

      if (!displayedMonth) {
        throw new Error("Calendar displayed month is missing");
      }

      if (displayedMonth < fixtureCalendarMonth) {
        await nextCalendarButton.click();
      } else {
        await previousCalendarButton.click();
      }
    }

    const fixtureDisplayedMonth = await calendar.getAttribute(
      'data-calendar-displayed-month'
    );

    if (fixtureDisplayedMonth !== fixtureCalendarMonth) {
      throw new Error(
        `Calendar did not reach fixture month ${fixtureCalendarMonth}: ${fixtureDisplayedMonth}`
      );
    }

    await calendar.locator(`[data-calendar-date="${fixtureStartDate}"]`).click();

    const timedCalendarEvent = calendar.locator('.calendar-event', {
      hasText: calendarEventTitle
    });

    await timedCalendarEvent.waitFor({ state: 'visible', timeout: 10000 });

    const calendarEventLink = timedCalendarEvent.getByRole('link', { name: calendarEventTitle });
    if (await calendarEventLink.getAttribute('href') !== 'https://example.com/calendar-event' ||
        await calendarEventLink.getAttribute('target') === '_blank') {
      throw new Error('Calendar new-tab: false did not produce a same-tab event link');
    }

    if (await timedCalendarEvent.locator('.calendar-event-time').count() !== 1) {
      throw new Error('Calendar timed event did not render its time label');
    }

    if (await timedCalendarEvent.evaluate(element =>
      element.classList.contains('calendar-event-without-time')
    )) {
      throw new Error('Calendar timed event incorrectly used continuation layout');
    }

    await calendar.locator(`[data-calendar-date="${fixtureEndDate}"]`).click();

    const continuedCalendarEvent = calendar.locator('.calendar-event', {
      hasText: calendarEventTitle
    });

    await continuedCalendarEvent.waitFor({ state: 'visible', timeout: 10000 });

    if (await continuedCalendarEvent.locator('.calendar-event-time').count() !== 0) {
      throw new Error('Calendar continuation event rendered a time label');
    }

    if (!(await continuedCalendarEvent.evaluate(element =>
      element.classList.contains('calendar-event-without-time')
    ))) {
      throw new Error('Calendar continuation event did not use full-width layout');
    }

    console.log('PASS stopwatch interaction');
    console.log('PASS timer persistence interaction');
    console.log('PASS calendar month navigation interaction');
    console.log('PASS calendar continuation presentation');
    console.log('PASS calendar instance new-tab override');

    await openPage(page, '/search-custom-content', coveragePath);

    await require('./search-check').checkSearch(page);

    const presentationWidget = page.locator('.visual-fixture-custom-api');
    const expandButton = presentationWidget.locator('[data-widget-expand]');
    await expandButton.waitFor({ state: 'visible', timeout: 10000 });
    await expandButton.click();

    let expandedDialog = page.locator('.widget-expand-dialog');
    await expandedDialog.waitFor({ state: 'visible', timeout: 10000 });

    await expandedDialog.getByText('Expanded repository details', {
      exact: true
    }).waitFor({ state: 'visible', timeout: 10000 });

    let expandedTable = expandedDialog.locator(
      '[data-glance-table="services"]'
    );
    let expandedChart = expandedDialog.locator(
      '[data-glance-chart="resources"]'
    );

    await expandedTable.waitFor({ state: 'visible', timeout: 10000 });
    await expandedChart.waitFor({ state: 'visible', timeout: 10000 });

    if (await expandedDialog.locator('.dt-container').count() !== 1) {
      throw new Error('Expanded Custom API table was not enhanced by DataTables');
    }

    const expandedRows = expandedTable.locator('tbody > tr');
    if (await expandedRows.count() !== 2) {
      throw new Error(
        `Expanded Custom API table rendered ${await expandedRows.count()} rows, want 2`
      );
    }

    if (
      !(await expandedRows.nth(0).innerText()).includes('Dashboard') ||
      !(await expandedRows.nth(1).innerText()).includes('Fixture API')
    ) {
      throw new Error('Expanded Custom API table did not preserve deterministic fixture rows');
    }

    let expandedChartCanvas = expandedChart.locator(
      'canvas[role="img"][aria-label="Expanded resource usage"]'
    );
    await expandedChartCanvas.waitFor({ state: 'visible', timeout: 10000 });

    if (await expandedChart.evaluate(element =>
      element.classList.contains('glance-chart-failed')
    )) {
      throw new Error('Expanded Custom API chart entered its failure state');
    }

    await expandedDialog.locator('.widget-expand-dialog-close').click();
    await expandedDialog.waitFor({ state: 'detached', timeout: 10000 });

    if (await page.locator('.widget-expand-dialog').count() !== 0) {
      throw new Error('Custom API expanded dialog was not removed after close');
    }

    await expandButton.click();

    expandedDialog = page.locator('.widget-expand-dialog');
    await expandedDialog.waitFor({ state: 'visible', timeout: 10000 });

    expandedTable = expandedDialog.locator('[data-glance-table="services"]');
    expandedChart = expandedDialog.locator('[data-glance-chart="resources"]');

    await expandedTable.waitFor({ state: 'visible', timeout: 10000 });
    await expandedChart.waitFor({ state: 'visible', timeout: 10000 });

    if (await expandedDialog.locator('.dt-container').count() !== 1) {
      throw new Error('Reopened Custom API table was not cleanly reinitialized');
    }

    expandedChartCanvas = expandedChart.locator(
      'canvas[role="img"][aria-label="Expanded resource usage"]'
    );
    await expandedChartCanvas.waitFor({ state: 'visible', timeout: 10000 });

    if (await expandedChart.evaluate(element =>
      element.classList.contains('glance-chart-failed')
    )) {
      throw new Error('Reopened Custom API chart entered its failure state');
    }

    await expandedDialog.locator('.widget-expand-dialog-close').click();
    await expandedDialog.waitFor({ state: 'detached', timeout: 10000 });

    console.log('PASS Custom API configured table enhancement');
    console.log('PASS Custom API configured chart enhancement');
    console.log('PASS Custom API expanded presentation initialization');
    console.log('PASS Custom API expanded presentation cleanup and reinitialization');

    await openPage(page, '/homelab-monitoring', coveragePath);

    const monitorTitle = page.locator('.visual-fixture-monitor .widget-header h2 a');
    if (await monitorTitle.getAttribute('href') !== 'https://github.com/samcro1967/glance' ||
        await monitorTitle.getAttribute('target') === '_blank') {
      throw new Error('Monitor title did not inherit its same-tab link policy');
    }
    console.log('PASS Monitor title uses the inherited same-tab link policy');

    const torrentWidget = page.locator('.visual-fixture-torrenting');
    await torrentWidget.locator('[data-widget-expand]').click();

    expandedDialog = page.locator('.widget-expand-dialog');
    await expandedDialog.waitFor({ state: 'visible', timeout: 10000 });

    const dialogTitle = expandedDialog.locator('.widget-expand-dialog-title');
    if ((await dialogTitle.innerText()).trim() !== 'Torrents') {
      throw new Error(`Expanded widget title was ${await dialogTitle.innerText()}, want Torrents`);
    }

    expandedTable = expandedDialog.locator('[data-glance-table-state="torrenting"]');
    await expandedTable.waitFor({ state: 'visible', timeout: 10000 });

    if (await expandedDialog.locator('.dt-container').count() !== 1) {
      throw new Error('Native Torrenting table was not enhanced by shared presentation tables');
    }

    const torrentFilter = expandedDialog.locator('.dt-search input');
    await torrentFilter.fill('Media Backup');
    if (await expandedTable.locator('tbody > tr').count() !== 1 ||
        !(await expandedTable.locator('tbody > tr').first().innerText()).includes('Media Backup')) {
      throw new Error('Native Torrenting table filter did not narrow the rendered rows');
    }

    await expandedDialog.locator('.widget-expand-dialog-close').click();
    await expandedDialog.waitFor({ state: 'detached', timeout: 10000 });
    await torrentWidget.locator('[data-widget-expand]').click();

    expandedDialog = page.locator('.widget-expand-dialog');
    await expandedDialog.waitFor({ state: 'visible', timeout: 10000 });
    expandedTable = expandedDialog.locator('[data-glance-table-state="torrenting"]');
    await expandedTable.waitFor({ state: 'visible', timeout: 10000 });

    if ((await expandedDialog.locator('.dt-search input').inputValue()) !== 'Media Backup') {
      throw new Error('Native table filter state did not survive expanded content reinitialization');
    }

    await expandedDialog.locator('.widget-expand-dialog-close').click();
    await expandedDialog.waitFor({ state: 'detached', timeout: 10000 });

    console.log('PASS native expanded table shared presentation enhancement');
    console.log('PASS native expanded table transient state restoration');
    console.log('PASS expanded widget visible title');

    await openPage(page, '/feeds-content', coveragePath);

    const disclosureWidget = page.locator('.visual-fixture-hacker-news');
    const disclosureList = disclosureWidget.locator('.collapsible-container');
    const disclosureButton = disclosureWidget.locator('.expand-toggle-button');
    const disclosureItems = disclosureList.locator('.collapsible-item');

    await disclosureButton.waitFor({ state: 'visible', timeout: 10000 });

    await disclosureButton.evaluate(async (button) => {
      const originalFont = button.style.fontFamily;
      try {
        button.style.fontFamily = 'serif';
        await document.fonts.load('12px "JetBrains Mono"');
        const icon = button.querySelector('.expand-toggle-button-icon');
        const style = getComputedStyle(icon, '::before');
        if (!style.fontFamily.includes('JetBrains Mono') || !style.content.includes('\uE0B1')) {
          throw new Error('Disclosure icon lost its bundled glyph font under custom typography');
        }
      } finally {
        button.style.fontFamily = originalFont;
      }
    });

    if (await disclosureButton.getAttribute('aria-expanded') !== 'false') {
      throw new Error('Disclosure control does not report collapsed initial state');
    }

    if ((await disclosureButton.textContent())?.trim().startsWith('Show more') !== true) {
      throw new Error('Disclosure control does not show the initial Show more label');
    }

    const disclosureItemCount = await disclosureItems.count();
    if (disclosureItemCount !== 3) {
      throw new Error(`Expected 3 collapsed Hacker News items, found ${disclosureItemCount}`);
    }

    for (let i = 0; i < disclosureItemCount; i++) {
      if (await disclosureItems.nth(i).isVisible()) {
        throw new Error(`Disclosure item ${i + 1} is visible before expansion`);
      }
    }

    await disclosureButton.click();

    if (await disclosureButton.getAttribute('aria-expanded') !== 'true') {
      throw new Error('Disclosure control does not report expanded state');
    }

    if ((await disclosureButton.textContent())?.trim().startsWith('Show less') !== true) {
      throw new Error('Disclosure control does not show the expanded Show less label');
    }

    for (let i = 0; i < disclosureItemCount; i++) {
      if (!await disclosureItems.nth(i).isVisible()) {
        throw new Error(`Disclosure item ${i + 1} remains hidden after expansion`);
      }
    }

    await disclosureButton.click();

    if (await disclosureButton.getAttribute('aria-expanded') !== 'false') {
      throw new Error('Disclosure control does not report collapsed state after collapse');
    }

    if ((await disclosureButton.textContent())?.trim().startsWith('Show more') !== true) {
      throw new Error('Disclosure control does not restore the Show more label');
    }

    for (let i = 0; i < disclosureItemCount; i++) {
      if (await disclosureItems.nth(i).isVisible()) {
        throw new Error(`Disclosure item ${i + 1} remains visible after collapse`);
      }
    }

    console.log('PASS shared disclosure expand/collapse contract');

    console.log('PASS contained frontend failure diagnostics');

    const failedPageContentURL = `${BASE_URL}/api/pages/layout-composition/layout/`;
    const failedPageBodySentinel = 'PAGE_CONTENT_500_BODY_MUST_NOT_BE_RENDERED';

    await page.route(failedPageContentURL, async route => {
      const footer = page.locator('footer.footer');
      await footer.waitFor({ state: 'attached' });
      if (await footer.evaluate(el => getComputedStyle(el).visibility) !== 'hidden') {
        throw new Error('Footer visible while page content is loading');
      }
      await route.fulfill({
        status: 500,
        contentType: 'text/plain',
        body: failedPageBodySentinel
      });
    });

    let pageContentLoadDiagnostic;

    const pageContentDiagnosticResponsePromise = page.waitForResponse(response => {
      if (
        response.request().method() !== 'POST' ||
        new URL(response.url()).pathname !== '/api/frontend-diagnostics' ||
        response.status() !== 204
      ) {
        return false;
      }

      const body = response.request().postData();
      if (!body) return false;

      try {
        const batch = JSON.parse(body);
        pageContentLoadDiagnostic = batch.events?.find(
          event => event.event === 'page_content_load_error'
        );
        return pageContentLoadDiagnostic !== undefined;
      } catch {
        return false;
      }
    });

    const failedPageResponse = await page.goto(`${BASE_URL}/layout-composition`, {
      waitUntil: 'domcontentloaded',
      timeout: 30000
    });

    if (!failedPageResponse || !failedPageResponse.ok()) {
      throw new Error(
        `Page shell failed while testing page-content recovery: HTTP ${failedPageResponse?.status()}`
      );
    }

    await page.locator('#page.content-ready[aria-busy="false"]').waitFor({
      state: 'attached',
      timeout: 10000
    });

    await pageContentDiagnosticResponsePromise;
    await page.unroute(failedPageContentURL);

    const pageLoadError = page.locator('.page-load-error');
    await pageLoadError.waitFor({ state: 'visible', timeout: 10000 });

    if (await page.locator('.page-loading-container').isVisible()) {
      throw new Error('Page loading indicator remains visible after page-content failure');
    }

    const failedPageContent = await page.locator('#page-content').innerHTML();
    if (failedPageContent.includes(failedPageBodySentinel)) {
      throw new Error('Failed page-content response body was injected into the page');
    }

    if (failedPageContent.trim().length !== 0) {
      throw new Error('Page content was initialized after its HTTP request failed');
    }

    if (!pageContentLoadDiagnostic) {
      throw new Error('Page-content HTTP failure did not reach frontend diagnostics');
    }

    if (!pageContentLoadDiagnostic.detail?.includes('500')) {
      throw new Error(
        `Page-content failure diagnostic is missing HTTP status detail: ${pageContentLoadDiagnostic.detail || '<empty>'}`
      );
    }

    if (await page.locator('footer.footer').evaluate(el => getComputedStyle(el).visibility) !== 'visible') {
      throw new Error('Footer hidden after page-content HTTP failure');
    }
    console.log('PASS page-content HTTP failure recovery');

    await Promise.all([
      page.waitForEvent('load'),
      page.locator('[data-page-retry]').click(),
    ]);
    await page.locator('#page[data-enhancements-ready="true"]').waitFor({ timeout: 10000 });
    if (await page.locator('.page-load-error').isVisible()) throw new Error('Manual page retry failed');
    console.log('PASS manual page-content retry');

    const timedOutPageContentURL = `${BASE_URL}/api/pages/feeds-content/layout/`;
    let timedOutPageContentDiagnostic;

    let releaseTimedOutRoute;
    const timedOutRouteReleased = new Promise(resolve => { releaseTimedOutRoute = resolve; });
    await page.route(timedOutPageContentURL, async route => {
      await timedOutRouteReleased;
      await route.abort().catch(() => {});
    });

    const timedOutPageContentDiagnosticPromise = page.waitForResponse(response => {
      if (
        response.request().method() !== 'POST' ||
        new URL(response.url()).pathname !== '/api/frontend-diagnostics' ||
        response.status() !== 204
      ) {
        return false;
      }

      const body = response.request().postData();
      if (!body) return false;

      try {
        const batch = JSON.parse(body);
        timedOutPageContentDiagnostic = batch.events?.find(
          event =>
            event.event === 'page_content_load_error' &&
            event.detail?.includes('TimeoutError') && event.detail?.includes('response headers')
        );
        return timedOutPageContentDiagnostic !== undefined;
      } catch {
        return false;
      }
    }, { timeout: 45000 });

    const timedOutPageResponse = await page.goto(`${BASE_URL}/feeds-content`, {
      waitUntil: 'domcontentloaded',
      timeout: 30000
    });

    if (!timedOutPageResponse || !timedOutPageResponse.ok()) {
      throw new Error(
        `Page shell failed while testing page-content timeout recovery: HTTP ${timedOutPageResponse?.status()}`
      );
    }

    await page.locator('#page.content-ready[aria-busy="false"]').waitFor({
      state: 'attached',
      timeout: 40000
    });

    await timedOutPageContentDiagnosticPromise;
    releaseTimedOutRoute();
    await page.unroute(timedOutPageContentURL);

    const timedOutPageLoadError = page.locator('.page-load-error');
    await timedOutPageLoadError.waitFor({ state: 'visible', timeout: 10000 });

    if (await page.locator('.page-loading-container').isVisible()) {
      throw new Error('Page loading indicator remains visible after page-content timeout');
    }

    const timedOutPageContent = await page.locator('#page-content').innerHTML();
    if (timedOutPageContent.trim().length !== 0) {
      throw new Error('Page content was initialized after its HTTP request timed out');
    }

    if (!timedOutPageContentDiagnostic) {
      throw new Error('Page-content timeout did not reach frontend diagnostics');
    }

    if (await page.locator('footer.footer').evaluate(el => getComputedStyle(el).visibility) !== 'visible') {
      throw new Error('Footer hidden after page-content timeout');
    }
    console.log('PASS page-content timeout recovery');

    if (browserErrors.length > 0) {
      throw new Error(`Unexpected browser error(s): ${browserErrors.join(' | ')}`);
    }

    console.log('PASS desktop page initialization');
    console.log('PASS desktop horizontal overflow');
    console.log('PASS desktop fixed header geometry');
    console.log('PASS group tab interaction');
    console.log('PASS theme picker interaction');
    console.log('PASS no unexpected browser errors');

    await collectCoverage(page, coveragePath);
    await context.close();

    const mobileContext = await browser.newContext({
      viewport: { width: 430, height: 900 },
      deviceScaleFactor: 1
    });
    const mobilePage = await mobileContext.newPage();
    await mobilePage.addInitScript(() => {
      window.__mobileViewportOverflow = 0;
      const sampleViewport = () => {
        const root = document.documentElement;
        if (root) {
          window.__mobileViewportOverflow = Math.max(
            window.__mobileViewportOverflow,
            root.scrollWidth - root.clientWidth
          );
        }
        requestAnimationFrame(sampleViewport);
      };
      requestAnimationFrame(sampleViewport);
    });

    await startCoverage(mobilePage, coveragePath);
    const mobileBrowserErrors = [];

    mobilePage.on('pageerror', error => {
      mobileBrowserErrors.push(error.message);
    });

    await openPage(mobilePage, "/utilities", coveragePath);

    await mobilePage.waitForFunction(() => {
      const tab = document.querySelector(
        ".mobile-navigation-page-links [data-page-status=layout-composition]"
      );
      return tab &&
        tab.classList.contains("nav-item-degraded") &&
        !tab.classList.contains("nav-item-current") &&
        !tab.querySelector(".nav-item-status").hidden;
    }, null, { timeout: 30000 });

    console.log("PASS native live-update connection reports inactive degraded page");

    await openPage(mobilePage, '/layout-composition', coveragePath);

    const transientMobileOverflow = await mobilePage.evaluate(
      () => window.__mobileViewportOverflow
    );
    if (transientMobileOverflow > 1) {
      throw new Error(
        `Mobile viewport temporarily overflows by ${transientMobileOverflow}px during initialization`
      );
    }
    console.log("PASS mobile initialization viewport stability");

    const mobileOverflow = await mobilePage.evaluate(() =>
      document.documentElement.scrollWidth - document.documentElement.clientWidth
    );
    if (mobileOverflow > 0) {
      throw new Error(`Mobile document overflows horizontally by ${mobileOverflow}px`);
    }

    const mobileShell = await mobilePage.evaluate(() => {
      const header = document.querySelector('.header-container');
      const navigation = document.querySelector('.mobile-navigation');

      if (!header || !navigation) {
        return null;
      }

      return {
        headerDisplay: getComputedStyle(header).display,
        navigationDisplay: getComputedStyle(navigation).display,
        navigationPosition: getComputedStyle(navigation).position
      };
    });

    if (mobileShell === null) {
      throw new Error('Mobile shell elements are missing');
    }

    if (mobileShell.headerDisplay !== 'none') {
      throw new Error(`Desktop header remains visible on mobile: display=${mobileShell.headerDisplay}`);
    }

    if (mobileShell.navigationDisplay === 'none' || mobileShell.navigationPosition !== 'fixed') {
      throw new Error(
        `Mobile navigation is not visible and fixed: display=${mobileShell.navigationDisplay} position=${mobileShell.navigationPosition}`
      );
    }

    const mobileMenuInput = mobilePage.locator('.mobile-navigation-page-links-input');
    if (await mobileMenuInput.count() !== 1) {
      throw new Error(`Expected exactly one mobile navigation menu control, found ${await mobileMenuInput.count()}`);
    }

    if (await mobileMenuInput.isChecked()) {
      throw new Error('Mobile navigation menu starts expanded on a clean load');
    }

    const mobileNavigation = mobilePage.locator('.mobile-navigation');
    const closedNavigationBox = await mobileNavigation.boundingBox();

    await mobileMenuInput.locator('xpath=..').click();

    if (!await mobileMenuInput.isChecked()) {
      throw new Error('Mobile navigation menu did not enter expanded state');
    }

    if (closedNavigationBox === null) {
      throw new Error('Mobile navigation has no collapsed geometry');
    }

    await mobilePage.waitForFunction(
      closedY => {
        const navigation = document.querySelector('.mobile-navigation');
        return navigation !== null && navigation.getBoundingClientRect().top < closedY;
      },
      closedNavigationBox.y
    );

    const openNavigationBox = await mobileNavigation.boundingBox();
    if (openNavigationBox === null || openNavigationBox.y >= closedNavigationBox.y) {
      throw new Error(
        `Mobile navigation did not expand upward: closedY=${closedNavigationBox.y} openY=${openNavigationBox?.y}`
      );
    }

    await mobileMenuInput.locator('xpath=..').click();

    if (await mobileMenuInput.isChecked()) {
      throw new Error('Mobile navigation menu did not return to collapsed state');
    }

    const mobileRadios = mobilePage.locator('.mobile-navigation-input');
    const mobileColumns = mobilePage.locator('.page-columns > .page-column');

    const radioCount = await mobileRadios.count();
    const columnCount = await mobileColumns.count();

    if (radioCount < 2 || radioCount !== columnCount) {
      throw new Error(
        `Canonical mobile fixture has invalid radio/column counts: radios=${radioCount} columns=${columnCount}`
      );
    }

    const checkedRadio = mobilePage.locator('.mobile-navigation-input:checked');
    if (await checkedRadio.count() !== 1) {
      throw new Error(`Expected exactly one selected mobile column, found ${await checkedRadio.count()}`);
    }

    const initialIndex = Number(await checkedRadio.getAttribute('value'));
    const initialVisibleColumns = [];

    for (let i = 0; i < columnCount; i++) {
      if (await mobileColumns.nth(i).isVisible()) {
        initialVisibleColumns.push(i);
      }
    }

    if (initialVisibleColumns.length !== 1 || initialVisibleColumns[0] !== initialIndex) {
      throw new Error(
        `Incorrect initial mobile column visibility: selected=${initialIndex} visible=${initialVisibleColumns.join(',')}`
      );
    }

    const nextIndex = initialIndex === 0 ? 1 : 0;
    await mobileRadios.nth(nextIndex).locator('xpath=..').click();

    const switchedVisibleColumns = [];
    for (let i = 0; i < columnCount; i++) {
      if (await mobileColumns.nth(i).isVisible()) {
        switchedVisibleColumns.push(i);
      }
    }

    if (switchedVisibleColumns.length !== 1 || switchedVisibleColumns[0] !== nextIndex) {
      throw new Error(
        `Mobile column switch failed: selected=${nextIndex} visible=${switchedVisibleColumns.join(',')}`
      );
    }

    await openPage(mobilePage, '/feeds-content', coveragePath);

    const mobileScrollGeometry = await mobilePage.evaluate(() => {
      const spacer = document.createElement('div');
      spacer.dataset.frontendCheckScrollSpacer = 'true';
      spacer.style.height = `${window.innerHeight}px`;
      spacer.style.flexShrink = '0';
      document.querySelector('.body-content')?.appendChild(spacer);

      return {
        scrollHeight: document.documentElement.scrollHeight,
        clientHeight: document.documentElement.clientHeight
      };
    });

    if (mobileScrollGeometry.scrollHeight <= mobileScrollGeometry.clientHeight) {
      throw new Error(
        `Mobile bottom-clearance test could not create scrollable geometry: scrollHeight=${mobileScrollGeometry.scrollHeight}px clientHeight=${mobileScrollGeometry.clientHeight}px`
      );
    }

    await mobilePage.evaluate(() =>
      // This assertion measures final clearance, not scroll animation.
      window.scrollTo({ top: document.documentElement.scrollHeight, behavior: 'instant' })
    );

    const mobileBottomGeometry = await mobilePage.evaluate(() => {
      const footer = document.querySelector('.footer');
      const navigation = document.querySelector('.mobile-navigation');
      const offset = document.querySelector('.mobile-navigation-offset');

      if (!footer || !navigation || !offset) {
        return null;
      }

      const footerRect = footer.getBoundingClientRect();
      const navigationRect = navigation.getBoundingClientRect();
      const offsetRect = offset.getBoundingClientRect();

      return {
        scrollY: window.scrollY,
        maximumScroll:
          document.documentElement.scrollHeight -
          document.documentElement.clientHeight,
        footerBottom: footerRect.bottom,
        navigationTop: navigationRect.top,
        navigationVisibleHeight: window.innerHeight - navigationRect.top,
        offsetHeight: offsetRect.height
      };
    });

    if (mobileBottomGeometry === null) {
      throw new Error('Mobile bottom-clearance elements are missing');
    }

    if (Math.abs(mobileBottomGeometry.scrollY - mobileBottomGeometry.maximumScroll) > 1) {
      throw new Error(
        `Mobile scroll did not reach bottom: scrollY=${mobileBottomGeometry.scrollY}px maximum=${mobileBottomGeometry.maximumScroll}px`
      );
    }

    if (mobileBottomGeometry.footerBottom > mobileBottomGeometry.navigationTop + 1) {
      throw new Error(
        `Mobile navigation obscures footer at maximum scroll: footer=${mobileBottomGeometry.footerBottom}px navigation=${mobileBottomGeometry.navigationTop}px`
      );
    }

    if (
      mobileBottomGeometry.offsetHeight + 1 <
      mobileBottomGeometry.navigationVisibleHeight
    ) {
      throw new Error(
        `Mobile navigation offset is too small: offset=${mobileBottomGeometry.offsetHeight}px visible-navigation=${mobileBottomGeometry.navigationVisibleHeight}px`
      );
    }

    if (mobileBrowserErrors.length > 0) {
      throw new Error(`Unexpected mobile browser error(s): ${mobileBrowserErrors.join(' | ')}`);
    }

    console.log('PASS mobile page initialization');
    console.log('PASS mobile horizontal overflow');
    console.log('PASS mobile navigation shell');
    console.log('PASS mobile navigation disclosure');
    console.log('PASS mobile primary column selection');
    console.log('PASS mobile column switching');
    console.log('PASS mobile bottom navigation clearance');
    console.log('PASS no unexpected mobile browser errors');
    console.log('Frontend checks passed.');

    await collectCoverage(mobilePage, coveragePath);
    await mobileContext.close();

    await require('./decorations-browser').runDecorationChecks(browser, BASE_URL);
    await require('./page-content-network').runPageContentNetworkChecks(browser, BASE_URL);
    writeCoverage(coveragePath);
  } finally {
    if (browser) await browser.close();
  }
}

main().catch(error => {
  console.error(`Frontend check failed: ${error.message}`);
  process.exitCode = 1;
});
