/*
 * 应用层指纹注入脚本。由 manager 经 CDP 的 Page.addScriptToEvaluateOnNewDocument
 * 在页面文档最早阶段注入，官方无指纹 Chromium 因此也能带一致指纹。
 *
 * 配置通过前置语句 window.__CM_FP_CONFIG__ = {...} 传入，字段与 Go 侧
 * FingerprintConfig 的 JSON tag 一一对应。全部逻辑不依赖外部库。
 *
 * 覆盖范围：navigator / screen / Intl 时区 / WebGL / Canvas / 地理位置 / webdriver。
 * 不覆盖：TCP TTL/MSS、JA4T、TLS ClientHello 等网络层指纹（靠代理出口）。
 */
;(function () {
  "use strict";

  var cfg = window.__CM_FP_CONFIG__ || {};
  var skip = {};
  (cfg.disableFingerprint || []).forEach(function (k) {
    skip[String(k).toLowerCase()] = true;
  });
  function enabled(name) {
    return !skip[name];
  }

  // 以 seed 为唯一熵源的确定性伪随机源，保证同一 profile 每次启动指纹一致。
  var seed = (Number(cfg.seed) >>> 0) || 1;
  function mulberry32() {
    var a = seed >>> 0;
    return function () {
      a = (a + 0x6d2b79f5) >>> 0;
      var t = a;
      t = Math.imul(t ^ (t >>> 15), t | 1);
      t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
      return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
    };
  }
  var rnd = mulberry32();
  function pick(arr) {
    return arr[Math.floor(rnd() * arr.length) % arr.length];
  }
  function define(obj, key, value) {
    try {
      Object.defineProperty(obj, key, { get: function () { return value; }, configurable: true });
    } catch (e) {}
  }

  // ---------------------------------------------------------------- navigator
  if (enabled("webdriver")) {
    try {
      Object.defineProperty(navigator, "webdriver", { get: function () { return undefined; }, configurable: true });
      delete Navigator.prototype.webdriver;
      delete navigator.webdriver;
    } catch (e) {}
  }

  var platform = cfg.platform || "windows";
  var platformMap = {
    windows: "Win32",
    linux: "Linux x86_64",
    macos: "MacIntel",
    android: "Linux armv8l",
    iphone: "iPhone"
  };
  var navPlatform = platformMap[String(platform).toLowerCase()] || platform;

  if (enabled("navigator")) {
    define(navigator, "platform", navPlatform);

    var hc = parseInt(cfg.hardwareConcurrency, 10);
    if (hc > 0) define(navigator, "hardwareConcurrency", hc);

    var dm = parseFloat(cfg.deviceMemory);
    if (dm > 0) define(navigator, "deviceMemory", dm);

    var lang = cfg.lang || "";
    if (lang) {
      define(navigator, "language", lang);
      define(navigator, "languages", [lang, lang.split("-")[0]]);
    }

    // navigator.userAgentData（Chromium 新 API）：让 platform / brands 与配置一致。
    if (navigator.userAgentData) {
      define(navigator.userAgentData, "platform", navPlatform);
      var brandName = cfg.brand || "Chrome";
      var major = (navigator.userAgent.match(/Chrome\/(\d+)/) || [])[1] || "120";
      define(navigator.userAgentData, "brands", [
        { brand: brandName, version: major },
        { brand: "Chromium", version: major },
        { brand: "Not?A_Brand", version: "99" }
      ]);
      if (navigator.userAgentData.getHighEntropyValues) {
        var origGetHEV = navigator.userAgentData.getHighEntropyValues.bind(navigator.userAgentData);
        navigator.userAgentData.getHighEntropyValues = function (hints) {
          return origGetHEV(hints).then(function (v) {
            var out = Object.assign({}, v);
            if (out.platform !== undefined) out.platform = navPlatform;
            if (out.brands !== undefined) out.brands = navigator.userAgentData.brands;
            return out;
          });
        };
      }
    }
  }

  // ------------------------------------------------------------------ screen
  var sw = 1920, sh = 1080;
  if (cfg.screen && /^\d+[xX]\d+$/.test(cfg.screen)) {
    var parts = cfg.screen.toLowerCase().split("x");
    sw = parseInt(parts[0], 10);
    sh = parseInt(parts[1], 10);
  }
  if (enabled("screen")) {
    define(screen, "width", sw);
    define(screen, "height", sh);
    define(screen, "availWidth", sw);
    define(screen, "availHeight", sh - 40);
    define(screen, "colorDepth", 24);
    define(screen, "pixelDepth", 24);
    define(window, "outerWidth", sw);
    define(window, "outerHeight", sh);
    define(window, "devicePixelRatio", pick([1, 1, 1, 1.25, 1.5, 2]));
  }

  // ------------------------------------------------------- Intl 时区一致性
  if (enabled("intl") && cfg.timezone) {
    try {
      var OrigDTF = Intl.DateTimeFormat;
      function WrappedDTF() {
        var f = new (Function.prototype.bind.apply(OrigDTF, [null].concat([].slice.call(arguments))))();
        var origOpts = f.resolvedOptions.bind(f);
        f.resolvedOptions = function () {
          var o = origOpts();
          o.timeZone = cfg.timezone;
          return o;
        };
        return f;
      }
      WrappedDTF.prototype = OrigDTF.prototype;
      WrappedDTF.supportedLocalesOf = OrigDTF.supportedLocalesOf;
      Intl.DateTimeFormat = WrappedDTF;
    } catch (e) {}
  }

  // ------------------------------------------------------------------ WebGL
  if (enabled("webgl")) {
    var vendor = "Google Inc. (Google)";
    var renderer = "ANGLE (Google, Vulkan 1.3.0 (SwiftShader Device (Subzero) (0x0000C0DE)), SwiftShader driver)";
    if (String(platform).toLowerCase() === "macos") {
      renderer = "ANGLE (Apple, ANGLE Metal Renderer: Apple M1, Unspecified Version)";
    } else if (String(platform).toLowerCase() === "android") {
      vendor = "Google Inc. (ARM)";
      renderer = "ANGLE (ARM, Mali-G78, OpenGL ES 3.2)";
    }
    function hookGL(proto) {
      if (!proto) return;
      var orig = proto.getParameter;
      proto.getParameter = function (p) {
        if (p === 0x9245) return vendor;   // UNMASKED_VENDOR_WEBGL
        if (p === 0x9246) return renderer; // UNMASKED_RENDERER_WEBGL
        return orig.apply(this, arguments);
      };
    }
    if (window.WebGLRenderingContext) hookGL(WebGLRenderingContext.prototype);
    if (window.WebGL2RenderingContext) hookGL(WebGL2RenderingContext.prototype);
  }

  // ------------------------------------------------------------------ Canvas
  if (enabled("canvas")) {
    var nr = Math.floor(rnd() * 16), ng = Math.floor(rnd() * 16), nb = Math.floor(rnd() * 16);
    var origToDataURL = HTMLCanvasElement.prototype.toDataURL;
    HTMLCanvasElement.prototype.toDataURL = function () {
      try {
        var ctx = this.getContext("2d");
        if (ctx) {
          var img = ctx.getImageData(0, 0, 1, 1);
          img.data[0] = (img.data[0] + nr) % 256;
          img.data[1] = (img.data[1] + ng) % 256;
          img.data[2] = (img.data[2] + nb) % 256;
          ctx.putImageData(img, 0, 0);
        }
      } catch (e) {}
      return origToDataURL.apply(this, arguments);
    };
  }

  // ------------------------------------------------------------- Geolocation
  if (enabled("geolocation") && cfg.location) {
    var loc = String(cfg.location).split(/[,，\s]+/).map(Number).filter(function (n) { return isFinite(n); });
    if (loc.length >= 2) {
      var lat = loc[0], lon = loc[1];
      function pos() {
        return {
          coords: {
            latitude: lat, longitude: lon, accuracy: 30,
            altitude: null, altitudeAccuracy: null, heading: null, speed: null
          },
          timestamp: Date.now()
        };
      }
      try {
        Object.defineProperty(navigator, "geolocation", {
          configurable: true,
          value: {
            getCurrentPosition: function (ok) { if (ok) ok(pos()); },
            watchPosition: function (ok) { return setInterval(function () { if (ok) ok(pos()); }, 1000); },
            clearWatch: function (id) { clearInterval(id); }
          }
        });
      } catch (e) {}
    }
  }
})();
