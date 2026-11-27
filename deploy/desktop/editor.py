"""Single-window note editor. No menus, shell, clipboard, files or network API."""
import base64
import io
import json
import os
import signal
import sys
import tkinter as tk

from PIL import ImageGrab


def main():
    root = tk.Tk()
    root.overrideredirect(True)
    root.geometry("520x760+0+0")
    root.configure(background="#f4f8f5")
    tk.Label(root, text="Botora · 隔离文本编辑器", bg="#185c49", fg="white",
             font=("Noto Sans CJK SC", 15), pady=12).pack(fill="x")
    editor = tk.Text(root, wrap="word", font=("Noto Sans CJK SC", 13), padx=14, pady=10)
    editor.pack(expand=True, fill="both", padx=10, pady=10)
    editor.focus_force()

    def read_text():
        return editor.get("1.0", "end-1c")

    def bounded(text):
        return len(text.encode("utf-8")) <= 8192 and "\x00" not in text

    # A service crash must not leave a retained editor indefinitely.
    signal.alarm(30 * 60)
    for line in sys.stdin.buffer:
        result = {"ok": False}
        try:
            request = json.loads(line)
            op = request["op"]
            root.update()
            if op == "start":
                text = request.get("text", "")
                if not bounded(text):
                    raise ValueError()
                editor.delete("1.0", "end")
                editor.insert("1.0", text)
            elif op == "read":
                result["text"] = read_text()
            elif op == "frame":
                with io.BytesIO() as output:
                    ImageGrab.grab(xdisplay=os.environ["DISPLAY"]).save(output, "JPEG", quality=68)
                    result["jpeg"] = base64.b64encode(output.getvalue()).decode("ascii")
            elif op == "insert":
                text = request["text"]
                if not bounded(read_text() + text):
                    raise ValueError()
                editor.insert("insert", text)
                editor.see("insert")
            elif op == "focus":
                x = request.get("x", 0) - editor.winfo_x()
                y = request.get("y", 0) - editor.winfo_y()
                if 0 <= y < editor.winfo_height():
                    editor.mark_set("insert", "@%d,%d" % (x, y))
            elif op == "backspace":
                if editor.compare("insert", ">", "1.0"):
                    editor.delete("insert-1c")
            elif op == "scroll":
                delta = request.get("delta", 0)
                if delta:
                    editor.yview_scroll(int(delta / 32) or (1 if delta > 0 else -1), "units")
            else:
                raise ValueError()
            root.update()
            result["ok"] = True
        except (ValueError, KeyError, OSError, tk.TclError):
            pass
        print(json.dumps(result, ensure_ascii=True), flush=True)


if __name__ == "__main__":
    main()
