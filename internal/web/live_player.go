package web

// playerJS plays each camera of the Live page. It uses the browser's own HLS
// where there is one, a small player on Media Source Extensions where there is
// not (or where the browser's own fails), and a still picture that is fetched
// again and again where the video cannot be played at all. No library, and
// nothing from outside the box.
//
// For testing, ?how=native, mse or still keeps to one way, and ?state=1 shows
// what the player knows.
const playerJS = `"use strict";
(function () {
  var query = new URLSearchParams(location.search);
  var forced = query.get("how");

  document.querySelectorAll("section.live").forEach(watch);

  function watch(card) {
    var video = card.querySelector("video");
    var img = card.querySelector("img.liveimg");
    var why = card.querySelector(".live-why");
    var behindLine = card.querySelector(".live-behind");
    var soundButton = card.querySelector(".live-sound");
    var sharpBox = card.querySelector(".live-sharp");
    var health = card.querySelector(".live-health");
    var stateLine = card.querySelector(".live-state");
    var key = "lifercam-live-sharp-" + card.dataset.camera;
    var opened = performance.now();
    var run = null;       // the attempt that is playing now
    var sound = false;    // the person asked for sound
    var last = { error: "", behind: null, first: null, codecs: "", restarts: 0 };

    stateLine.hidden = !query.has("state");
    if (sharpBox) {
      try { sharpBox.checked = localStorage.getItem(key) === "1"; } catch (e) {}
      sharpBox.addEventListener("change", function () {
        try { localStorage.setItem(key, sharpBox.checked ? "1" : "0"); } catch (e) {}
        opened = performance.now();
        last.first = null;
        start();
      });
    }
    soundButton.addEventListener("click", function () {
      sound = !sound;
      video.muted = !sound;
      if (sound) video.play().catch(function () {});
      label();
    });
    function label() { soundButton.textContent = sound ? "Sound off" : "Sound on"; }

    function say(text) {
      why.textContent = text;
      why.hidden = !text;
    }
    function behind(seconds) {
      last.behind = seconds;
      behindLine.hidden = !(seconds > 4);
      if (seconds > 4) behindLine.textContent = "About " + Math.round(seconds) + " seconds behind.";
    }
    function stateFrom(response) {
      var s = response.headers.get("X-Live-State");
      if (s) health.textContent = s;
    }

    // stop ends the running attempt: its timers and requests do nothing after.
    function stop() {
      if (!run) return;
      run.over = true;
      clearTimeout(run.timer);
      run = null;
      video.onerror = null;
      video.removeAttribute("src");
      video.load();
      behind(null);
    }
    function later(r, ms, fn) {
      if (!r.over) r.timer = setTimeout(function () { if (!r.over) fn(); }, ms);
    }
    function start(tried) {
      stop();
      var r = run = { over: false, tried: tried || {}, how: "", moved: performance.now(), at: -1 };
      r.base = card.dataset.base + (sharpBox && sharpBox.checked ? "sharp/" : "small/");
      video.hidden = false;
      img.hidden = true;
      soundButton.hidden = false;
      video.muted = !sound;
      say("");
      if (forced === "still") return still(r);
      wait(r);
    }
    function restart(reason) {
      last.error = reason;
      last.restarts++;
      var tried = run && run.tried;
      start(tried);
    }

    function playlist(r) {
      return fetch(r.base + "index.m3u8", { cache: "no-store" }).then(function (res) {
        if (r.over) return null;
        stateFrom(res);
        if (res.status === 503) return null;
        if (!res.ok) throw new Error("the camera is not here (" + res.status + ")");
        var age = parseFloat(res.headers.get("X-Live-Age")) || 0;
        return res.text().then(function (text) { return parse(text, age); });
      });
    }
    function parse(text, age) {
      var list = { map: "", segments: [], target: 1, age: age, at: performance.now() };
      var seq = 0, length = 0;
      text.split("\n").forEach(function (line) {
        line = line.trim();
        var m;
        if ((m = line.match(/^#EXT-X-MAP:URI="([^"]+)"/))) list.map = m[1];
        else if ((m = line.match(/^#EXT-X-MEDIA-SEQUENCE:(\d+)/))) seq = +m[1];
        else if ((m = line.match(/^#EXT-X-TARGETDURATION:(\d+)/))) list.target = +m[1];
        else if ((m = line.match(/^#EXTINF:([\d.]+)/))) length = +m[1];
        else if (line && line[0] !== "#") list.segments.push({ seq: seq++, name: line, length: length });
      });
      return list;
    }

    // wait asks until there is a playlist, reads what is in the stream and
    // picks a way to play it.
    function wait(r) {
      playlist(r).then(function (list) {
        if (r.over) return;
        if (!list || !list.map) { say("Starting."); return later(r, 1000, function () { wait(r); }); }
        // The browser's own player (seen in Edge) gives up on a playlist that
        // has only just begun, so it is handed one with three segments.
        if (nativeHere && (!oursFirst || forced === "native") && forced !== "mse" && !r.tried.native && list.segments.length < 3) {
          say("Starting.");
          return later(r, 700, function () { wait(r); });
        }
        return fetch(r.base + list.map, { cache: "no-store" }).then(function (res) {
          if (!res.ok) throw new Error("the stream started again");
          last.codecs = res.headers.get("X-Live-Codecs") || "";
          return res.arrayBuffer();
        }).then(function (init) {
          if (r.over) return;
          say("");
          r.map = list.map;
          soundButton.hidden = !/mp4a|opus/.test(last.codecs);
          choose(r, list, init);
        });
      }).catch(function (e) {
        if (r.over) return;
        last.error = e.message;
        say("Starting.");
        later(r, 2000, function () { wait(r); });
      });
    }

    var Source = window.MediaSource || window.ManagedMediaSource;
    var nativeHere = video.canPlayType("application/vnd.apple.mpegurl") !== "";
    // Where the browser has MediaSource (Edge, Chrome, Firefox, Safari on a
    // computer) our own player goes first: measured in Edge it starts a second
    // or two sooner and stays about 1.5 s closer to live than the browser's own
    // HLS player. An iPhone has no MediaSource and plays HLS itself.
    var oursFirst = !!window.MediaSource;
    function mime() { return 'video/mp4; codecs="' + last.codecs + '"'; }

    function choose(r, list, init) {
      var native = nativeHere;
      var mse = !!Source && !!last.codecs && Source.isTypeSupported(mime());
      if (oursFirst && mse && !r.tried.mse && (!forced || forced === "mse")) return playMSE(r, list, init);
      if (native && !r.tried.native && (!forced || forced === "native")) return playNative(r, list);
      if (mse && !r.tried.mse && (!forced || forced === "mse")) return playMSE(r, list, init);
      unplayable(r);
    }

    // failed is called when one way of playing did not work: the other is
    // tried, and then the still picture.
    function failed(r, reason) {
      if (r.over) return;
      last.error = reason;
      r.tried[r.how] = true;
      start(r.tried);
    }
    function unplayable(r) {
      var hevc = /^h(vc|ev)1/.test(last.codecs);
      say("This browser cannot play " + (hevc ? "this camera's H.265 video" : "this camera's video") +
        ", so here is a still picture, without sound.");
      still(r);
    }

    function errored(r) {
      video.onerror = function () {
        var e = video.error;
        if (!e || r.over) return;
        var text = "video error " + e.code + (e.message ? ": " + e.message : "");
        if (e.code === 2) return restart(text); // the network, not the video
        failed(r, text);
      };
    }

    // check runs while a video plays: it notes the first picture, jumps to the
    // live end when left behind, and notices a picture that has stopped.
    function check(r, list) {
      var now = performance.now();
      if (last.first === null && video.currentTime > 0 && video.videoWidth > 0 && video.readyState >= 2) {
        last.first = Math.round(now - opened);
      }
      var buffered = video.buffered;
      if (buffered.length) {
        var end = buffered.end(buffered.length - 1);
        var from = buffered.start(buffered.length - 1);
        var most = Math.max(4, 3 * list.target);
        if (video.currentTime < buffered.start(0) - 0.1 || end - video.currentTime > most) {
          video.currentTime = Math.max(from, end - Math.max(1.5, 1.5 * list.target));
        }
        // The browser's own player usually has not fetched the newest segment
        // yet, and does not say so: one segment is counted for it.
        var unfetched = r.how === "native" ? list.target : 0;
        behind(list.age + unfetched + Math.max(0, end - video.currentTime));
      }
      if (video.paused && video.readyState >= 2) {
        video.play().catch(function () {
          // Sound without a press is refused: play on without it.
          if (!video.muted) { sound = false; video.muted = true; label(); }
        });
      }
      // A browser may hold a video back in a tab nobody sees: that is no fault.
      if (video.currentTime !== r.at || document.hidden) { r.at = video.currentTime; r.moved = now; }
      // Sound that plays with no picture means the picture cannot be shown.
      if (video.currentTime > 3 && video.videoWidth === 0) { failed(r, "no picture in the video"); return false; }
      if (now - r.moved > 12000) {
        if (r.at <= 0 && last.restarts > 1) failed(r, "the video did not start");
        else restart("the video stopped");
        return false;
      }
      return true;
    }

    function playNative(r, first) {
      r.how = "native";
      errored(r);
      video.src = r.base + "index.m3u8";
      video.play().catch(function () {});
      var list = first;
      (function tick() {
        playlist(r).then(function (next) {
          if (r.over) return;
          if (next) {
            if (next.map !== r.map) return restart("the stream started again");
            list = next;
          }
          if (check(r, list)) later(r, 1000, tick);
        }).catch(function (e) {
          if (r.over) return;
          last.error = e.message;
          if (check(r, list)) later(r, 2000, tick);
        });
      })();
    }

    // playMSE feeds the video element the segments itself: the init segment,
    // then each new segment in order, keeping about half a minute.
    function playMSE(r, first, init) {
      r.how = "mse";
      errored(r);
      var source = new Source();
      var buffer = null, next = null;
      if (window.ManagedMediaSource && source instanceof window.ManagedMediaSource) video.disableRemotePlayback = true;
      var url = URL.createObjectURL(source);
      video.src = url;

      function done() {
        return new Promise(function (resolve, reject) {
          buffer.addEventListener("updateend", resolve, { once: true });
          buffer.addEventListener("error", function () { reject(new Error("a segment was refused")); }, { once: true });
        });
      }
      function append(data) {
        var p = done();
        buffer.appendBuffer(data);
        return p;
      }
      function trim(keep) {
        var b = buffer.buffered;
        if (!b.length || video.currentTime - b.start(0) <= keep + 5) return Promise.resolve();
        var p = done();
        buffer.remove(b.start(0), video.currentTime - keep);
        return p;
      }
      function take(list) {
        // Begin near the live end; after that, take every segment not yet taken.
        if (next === null) next = list.segments[Math.max(0, list.segments.length - 2)].seq;
        var todo = list.segments.filter(function (s) { return s.seq >= next; });
        return todo.reduce(function (chain, s) {
          return chain.then(function () {
            return fetch(r.base + s.name, { cache: "no-store" }).then(function (res) {
              if (!res.ok) { next = s.seq + 1; return null; } // gone already
              return res.arrayBuffer();
            }).then(function (data) {
              if (r.over || !data) return;
              return append(data).then(function () { next = s.seq + 1; });
            });
          });
        }, Promise.resolve());
      }
      function tick(list) {
        take(list).then(function () {
          if (r.over) return;
          return trim(25);
        }).then(function () {
          if (r.over || !check(r, list)) return;
          later(r, 700, function () {
            playlist(r).then(function (fresh) {
              if (r.over) return;
              if (fresh && fresh.map !== r.map) return restart("the stream started again");
              tick(fresh || list);
            }).catch(function (e) {
              if (r.over) return;
              last.error = e.message;
              tick(list);
            });
          });
        }).catch(function (e) {
          if (r.over) return;
          if (e.name === "QuotaExceededError") {
            return trim(5).then(function () { later(r, 500, function () { tick(list); }); });
          }
          // An error of the video element says more, and comes by itself.
          later(r, 500, function () { if (!video.error) restart(e.message); });
        });
      }

      source.addEventListener("sourceopen", function () {
        URL.revokeObjectURL(url);
        if (r.over) return;
        try {
          buffer = source.addSourceBuffer(mime());
        } catch (e) {
          return failed(r, e.message);
        }
        append(init).then(function () { if (!r.over) tick(first); })
          .catch(function (e) { failed(r, e.message); });
      }, { once: true });
      video.play().catch(function () {});
    }

    function still(r) {
      r.how = "still";
      video.hidden = true;
      img.hidden = false;
      soundButton.hidden = true;
      behind(null);
      (function tick() {
        var asked = performance.now();
        fetch(card.dataset.base + "still.jpg", { cache: "no-store" }).then(function (res) {
          if (r.over) return;
          stateFrom(res);
          if (!res.ok) { behindLine.hidden = false; behindLine.textContent = "No picture from the camera just now."; return; }
          behindLine.hidden = true;
          return res.blob().then(function (blob) {
            if (r.over) return;
            var old = img.src;
            img.src = URL.createObjectURL(blob);
            if (old) URL.revokeObjectURL(old);
            if (last.first === null) last.first = Math.round(performance.now() - opened);
          });
        }).catch(function (e) {
          if (!r.over) last.error = e.message;
        }).then(function () {
          later(r, Math.max(100, 1000 - (performance.now() - asked)), tick);
        });
      })();
    }

    // What the player knows, for someone looking into a problem.
    setInterval(function () {
      var q = video.getVideoPlaybackQuality ? video.getVideoPlaybackQuality() : null;
      stateLine.textContent = JSON.stringify({
        camera: card.dataset.camera,
        stream: sharpBox && sharpBox.checked ? "sharp" : "small",
        how: run ? run.how : "",
        currentTime: Math.round(video.currentTime * 100) / 100,
        readyState: video.readyState,
        videoWidth: video.videoWidth,
        videoHeight: video.videoHeight,
        frames: q ? q.totalVideoFrames : null,
        droppedFrames: q ? q.droppedVideoFrames : null,
        audioBytes: video.webkitAudioDecodedByteCount,
        muted: video.muted,
        paused: video.paused,
        stillWidth: img.hidden ? 0 : img.naturalWidth,
        codecs: last.codecs,
        firstPictureMs: last.first,
        behind: last.behind === null ? null : Math.round(last.behind * 10) / 10,
        restarts: last.restarts,
        error: last.error,
        said: why.textContent
      });
    }, 500);

    // Coming back to the page, a player that had given up tries the video again.
    document.addEventListener("visibilitychange", function () {
      if (!document.hidden && run && run.how === "still" && forced !== "still") start();
    });

    label();
    start();
  }
})();
`
