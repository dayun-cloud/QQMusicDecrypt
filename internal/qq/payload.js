/*
 * QQ音乐解密 payload —— 注入到运行中的 QQMusic.exe 执行。
 *
 * 原理:QQMusicCommon.dll 导出了 C++ 类 EncAndDesMediaFile,它是客户端自己用来
 * 读取加密媒体文件的类。它的 Open/Read 在正常读取流程内部会透明解密,所以直接
 * 把它的成员函数当普通文件读取器调用即可拿到明文,无需自己实现任何算法或密钥推导。
 *
 * 该 DLL 为 32 位(ia32),成员函数使用 thiscall(this 指针走 ECX),由 Frida 处理。
 * 同时兼容 x64 的修饰名,便于日后适配 64 位客户端。
 */
(function () {
  var MANIFEST = __QQDECRYPT_MANIFEST__;

  // 一次性读取的阈值:小于它就直接整块读(与参考实现一致),超过则分块,避免大文件分配失败
  var SINGLE_READ_LIMIT = 64 * 1024 * 1024;
  var CHUNK_SIZE = 8 * 1024 * 1024;

  var RESULT = {
    fatal: null,
    arch: null,
    pointerSize: null,
    moduleBase: null,
    functions: {},
    jobs: [],
    finished: false
  };

  function flush() {
    try {
      var f = new File(MANIFEST.resultPath, "wb");
      f.write(JSON.stringify(RESULT));
      f.close();
    } catch (e) {
      // 结果文件写不出去时无能为力,宿主侧会因超时报错
    }
  }

  function findFunctions() {
    var mod = Process.findModuleByName("QQMusicCommon.dll");
    if (!mod) {
      RESULT.fatal = "QQMusicCommon.dll 未加载,请确认 QQ 音乐已正常启动";
      return null;
    }
    RESULT.moduleBase = mod.base.toString();

    // x86(QAE)与 x64(QEAA)两套 MSVC 修饰名都列上
    var wanted = {
      ctor: ["??0EncAndDesMediaFile@@QAE@XZ", "??0EncAndDesMediaFile@@QEAA@XZ"],
      dtor: ["??1EncAndDesMediaFile@@QAE@XZ", "??1EncAndDesMediaFile@@QEAA@XZ"],
      open: ["?Open@EncAndDesMediaFile@@QAE_NPB_W_N1@Z", "?Open@EncAndDesMediaFile@@QEAA_NPEB_W_N1@Z"],
      getSize: ["?GetSize@EncAndDesMediaFile@@QAEKXZ", "?GetSize@EncAndDesMediaFile@@QEAAKXZ"],
      read: ["?Read@EncAndDesMediaFile@@QAEKPAEK_J@Z", "?Read@EncAndDesMediaFile@@QEAAKPEAEK_J@Z"],
      close: ["?Close@EncAndDesMediaFile@@QAEXXZ", "?Close@EncAndDesMediaFile@@QEAAXXZ"],
      isOpen: ["?IsOpen@EncAndDesMediaFile@@QAE_NXZ", "?IsOpen@EncAndDesMediaFile@@QEAA_NXZ"]
    };

    var byName = {};
    mod.enumerateExports().forEach(function (e) {
      if (e.type === "function") byName[e.name] = e.address;
    });

    var found = {};
    Object.keys(wanted).forEach(function (key) {
      found[key] = null;
      for (var i = 0; i < wanted[key].length; i++) {
        if (byName[wanted[key][i]]) {
          found[key] = byName[wanted[key][i]];
          break;
        }
      }
    });
    return found;
  }

  function detectContainer(head) {
    var b = new Uint8Array(head);
    if (b.length >= 4 && b[0] === 0x66 && b[1] === 0x4c && b[2] === 0x61 && b[3] === 0x43) return "flac";
    if (b.length >= 4 && b[0] === 0x4f && b[1] === 0x67 && b[2] === 0x67 && b[3] === 0x53) return "ogg";
    if (b.length >= 12 && b[4] === 0x66 && b[5] === 0x74 && b[6] === 0x79 && b[7] === 0x70) return "m4a";
    if (b.length >= 12 && b[0] === 0x52 && b[1] === 0x49 && b[2] === 0x46 && b[3] === 0x46) return "wav";
    if (b.length >= 3 && b[0] === 0x49 && b[1] === 0x44 && b[2] === 0x33) return "mp3";
    if (b.length >= 2 && b[0] === 0xff && (b[1] & 0xe0) === 0xe0) return "mp3";
    return "bin";
  }

  function runJob(fns, job) {
    var startedAt = Date.now();
    var rec = {
      id: job.id,
      src: job.src,
      dst: job.dst,
      tmp: job.tmp,
      status: "failed",
      message: "",
      size: 0,
      read: 0,
      container: "bin",
      elapsed: 0
    };

    var obj = null;
    try {
      var Ctor = new NativeFunction(fns.ctor, "pointer", ["pointer"], "thiscall");
      var Dtor = new NativeFunction(fns.dtor, "void", ["pointer"], "thiscall");
      var Open = new NativeFunction(fns.open, "bool", ["pointer", "pointer", "bool", "bool"], "thiscall");
      var GetSize = new NativeFunction(fns.getSize, "uint32", ["pointer"], "thiscall");
      var Read = new NativeFunction(fns.read, "uint32", ["pointer", "pointer", "uint32", "int64"], "thiscall");
      var Close = fns.close ? new NativeFunction(fns.close, "void", ["pointer"], "thiscall") : null;

      obj = Memory.alloc(0x28);
      Ctor(obj);

      var opened = Open(obj, Memory.allocUtf16String(job.src), 1, 0);
      if (!opened) {
        rec.message = "客户端拒绝打开该文件:该文件没有可用的解密密钥(通常是尚未在客户端下载/播放过的缓存文件)";
        if (Close) { try { Close(obj); } catch (e) {} }
        Dtor(obj);
        rec.elapsed = (Date.now() - startedAt) / 1000;
        return rec;
      }

      var size = GetSize(obj);
      rec.size = size;
      if (!size) {
        rec.message = "客户端报告文件长度为 0";
        if (Close) { try { Close(obj); } catch (e) {} }
        Dtor(obj);
        rec.elapsed = (Date.now() - startedAt) / 1000;
        return rec;
      }

      // 必须写入纯 ASCII 临时路径:Frida 的 File API 在 Windows 下遇到非 ASCII
      // 路径会抛 "Illegal byte sequence"。最终文件名由宿主侧改回。
      var out = new File(job.tmp, "wb");
      var total = 0;
      var head = null;

      if (size <= SINGLE_READ_LIMIT) {
        // 与参考实现一致:一次性整块读取
        var whole = Memory.alloc(size);
        var got = Read(obj, whole, size, 0);
        if (got > 0) {
          head = whole.readByteArray(Math.min(16, got));
          out.write(whole.readByteArray(got));
          total = got;
        }
        // 若未读满,用偏移续读补齐
        while (total > 0 && total < size) {
          var rest = Read(obj, whole.add(total), size - total, total);
          if (rest <= 0) break;
          out.write(whole.add(total).readByteArray(rest));
          total += rest;
        }
      } else {
        var chunk = Memory.alloc(CHUNK_SIZE);
        var off = 0;
        while (off < size) {
          var want = Math.min(CHUNK_SIZE, size - off);
          var n = Read(obj, chunk, want, off);
          if (n <= 0) break;
          if (off === 0) head = chunk.readByteArray(Math.min(16, n));
          out.write(chunk.readByteArray(n));
          total += n;
          off += n;
        }
      }
      out.close();

      if (Close) { try { Close(obj); } catch (e) {} }
      Dtor(obj);

      rec.read = total;
      if (head) rec.container = detectContainer(head);

      if (total !== size) {
        rec.message = "读取长度与客户端报告的明文长度不一致(" + total + "/" + size + "),文件可能不完整";
      } else if (rec.container === "bin") {
        rec.message = "读到的数据不是可识别的音频容器,解密结果可能无效";
      } else {
        rec.status = "ok";
      }
    } catch (e) {
      rec.message = "异常: " + String(e) + (e && e.stack ? " | " + e.stack : "");
      if (obj) { try { new NativeFunction(fns.dtor, "void", ["pointer"], "thiscall")(obj); } catch (e2) {} }
    }

    rec.elapsed = (Date.now() - startedAt) / 1000;
    return rec;
  }

  try {
    RESULT.arch = Process.arch;
    RESULT.pointerSize = Process.pointerSize;
    flush();

    var fns = findFunctions();
    if (!fns) {
      RESULT.finished = true;
      flush();
      return;
    }

    Object.keys(fns).forEach(function (k) { RESULT.functions[k] = fns[k] ? fns[k].toString() : null; });
    flush();

    var required = ["ctor", "dtor", "open", "getSize", "read"];
    var missing = required.filter(function (k) { return !fns[k]; });
    if (missing.length) {
      RESULT.fatal = "QQMusicCommon.dll 中缺少必需函数: " + missing.join(", ") +
        "(客户端版本可能已变更)";
      RESULT.finished = true;
      flush();
      return;
    }

    for (var i = 0; i < MANIFEST.jobs.length; i++) {
      var rec = runJob(fns, MANIFEST.jobs[i]);
      RESULT.jobs.push(rec);
      flush();
    }

    RESULT.finished = true;
    flush();
  } catch (e) {
    RESULT.fatal = "payload 顶层异常: " + String(e);
    RESULT.finished = true;
    flush();
  }
})();
