'use strict';

// Tells when a page has drawn something of its own. Until then a blank frame is
// the gap between two documents and is worth hiding. Afterwards a nearly empty
// frame is what the page looks like, and hiding it only delays the picture.
const FIRST_PAINT_SCRIPT = `new Promise(function (done) {
  try {
    new PerformanceObserver(function (list, observer) {
      if (list.getEntriesByName('first-contentful-paint').length) {
        observer.disconnect();
        done(true);
      }
    }).observe({ type: 'paint', buffered: true });
  } catch (e) {}
})`;

// trackFirstPaint keeps tab.contentPainted. onPainted runs once per document.
// The page can tamper with the answer; all it can change is whether its own
// blank frames are shown.
function trackFirstPaint(tab, webContents, onPainted) {
  let documentSeq = 0;
  webContents.on('did-start-navigation', (details) => {
    if (!details.isMainFrame || details.isSameDocument) return;
    documentSeq++;
    tab.contentPainted = false;
  });
  webContents.on('did-navigate', () => {
    const seq = documentSeq;
    // The frame, not webContents.executeJavaScript: that one waits for the load
    // to finish, and one slow image would hold the picture back.
    webContents.mainFrame.executeJavaScript(FIRST_PAINT_SCRIPT).then((painted) => {
      if (painted !== true || seq !== documentSeq || tab.contentPainted) return;
      tab.contentPainted = true;
      onPainted();
    }).catch(() => {}); // the document went away first
  });
}

module.exports = { FIRST_PAINT_SCRIPT, trackFirstPaint };
