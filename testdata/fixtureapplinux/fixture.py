#!/usr/bin/env python3
"""Fixture app for the Linux computer E2E tests.

It mirrors the macOS/Windows fixtures: a main window with named controls,
plus optional slider and icon captcha windows. Actions are appended to
FIXTURE_STATE so the test can verify synthetic input.
"""

import colorsys
import math
import os
import sys
import warnings

import cairo
import gi

gi.require_version("Gtk", "3.0")
gi.require_version("Gdk", "3.0")
gi.require_version("Atk", "1.0")

from gi.repository import Atk, Gdk, GLib, Gtk

warnings.filterwarnings("ignore", category=DeprecationWarning)

STATE_PATH = os.environ.get("FIXTURE_STATE", "")

PIECE_SIZE = 44
PIECE_START = 24
THUMB_SIZE = 48

ICON_ITEMS = [
    (0, 30, 150, 56, 56),
    (1, 130, 150, 56, 56),
    (2, 330, 150, 56, 56),
    (3, 60, 50, 56, 56),
    (4, 210, 50, 56, 56),
    (5, 380, 50, 56, 56),
]


def record(key):
    if not STATE_PATH:
        return

    with open(STATE_PATH, "a", encoding="utf-8") as handle:
        handle.write(key + "\n")


def accessible(widget, name):
    widget.get_accessible().set_name(name)


def accessible_group(widget, name):
    acc = widget.get_accessible()
    acc.set_name(name)
    acc.set_role(Atk.Role.PANEL)


def plane_path(cr, x, y, width, height):
    points = [
        (x + width * 0.00, y + height * 0.45),
        (x + width * 0.55, y + height * 0.78),
        (x + width * 1.00, y + height * 0.55),
        (x + width * 0.72, y + height * 0.34),
        (x + width * 0.58, y + height * 0.00),
        (x + width * 0.35, y + height * 0.18),
        (x + width * 0.18, y + height * 0.32),
    ]

    cr.move_to(*points[0])
    for point in points[1:]:
        cr.line_to(*point)

    cr.close_path()


def draw_glyph(cr, index, rect, r, g, b):
    x, y, width, height = rect
    cx = x + width / 2
    cy = y + height / 2
    radius = min(width, height) / 2

    cr.set_source_rgb(r, g, b)

    if index == 0:
        cr.move_to(cx, cy - radius)
        cr.line_to(cx + radius, cy + radius)
        cr.line_to(cx - radius, cy + radius)
        cr.close_path()
        cr.fill()
    elif index == 1:
        cr.arc(cx, cy, radius, 0, 2 * math.pi)
        cr.fill()
    elif index == 2:
        cr.rectangle(cx - radius, cy - radius, radius * 2, radius * 2)
        cr.fill()
    elif index == 3:
        cr.move_to(cx, cy - radius)
        cr.line_to(cx + radius, cy)
        cr.line_to(cx, cy + radius)
        cr.line_to(cx - radius, cy)
        cr.close_path()
        cr.fill()
    elif index == 4:
        cr.rectangle(cx - radius, cy - radius / 3, radius * 2, radius * 2 / 3)
        cr.fill()
        cr.rectangle(cx - radius / 3, cy - radius, radius * 2 / 3, radius * 2)
        cr.fill()
    else:
        for point in range(10):
            angle = -math.pi / 2 + point * math.pi / 5
            length = radius if point % 2 == 0 else radius * 0.45
            px = cx + math.cos(angle) * length
            py = cy + math.sin(angle) * length

            if point == 0:
                cr.move_to(px, py)
            else:
                cr.line_to(px, py)

        cr.close_path()
        cr.fill()


def draw_badge(cr, position, rect):
    x, y, width, height = rect
    bx = x + width + 8
    by = y + height / 2

    cr.set_source_rgb(0.18, 0.75, 0.35)
    cr.arc(bx, by, 15, 0, 2 * math.pi)
    cr.fill()

    cr.set_source_rgb(1, 1, 1)
    cr.set_line_width(2)
    cr.arc(bx, by, 13.5, 0, 2 * math.pi)
    cr.stroke()

    cr.select_font_face("Sans", cairo.FONT_SLANT_NORMAL, cairo.FONT_WEIGHT_BOLD)
    cr.set_font_size(17)
    text = str(position + 1)
    extents = cr.text_extents(text)
    cr.move_to(bx - extents.width / 2 - extents.x_bearing, by - extents.height / 2 - extents.y_bearing)
    cr.show_text(text)


class SliderCaptcha:
    def __init__(self, window_title):
        self.window = Gtk.Window(title=window_title)
        self.window.set_wmclass("fixtureapp", "FixtureApp")
        self.window.set_default_size(420, 320)
        self.window.set_resizable(False)

        self.fixed = Gtk.Fixed()
        self.window.add(self.fixed)

        self.title = Gtk.Label(label="请完成拼图验证")
        self.title.set_size_request(300, 24)
        self.title.set_xalign(0)
        self.fixed.put(self.title, 30, 15)

        self.photo = Gtk.DrawingArea()
        self.photo.set_size_request(360, 180)
        accessible_group(self.photo, "Puzzle Photo")
        self.photo.connect("draw", self.draw_photo)
        self.fixed.put(self.photo, 30, 60)

        self.track = Gtk.DrawingArea()
        self.track.set_size_request(360, 26)
        self.track.add_events(
            Gdk.EventMask.BUTTON_PRESS_MASK
            | Gdk.EventMask.BUTTON_RELEASE_MASK
            | Gdk.EventMask.POINTER_MOTION_MASK
        )
        accessible_group(self.track, "Slider Track")
        self.track.connect("draw", self.draw_track)
        self.track.connect("button-press-event", self.on_press)
        self.track.connect("motion-notify-event", self.on_motion)
        self.track.connect("button-release-event", self.on_release)
        self.fixed.put(self.track, 30, 250)

        self.message = Gtk.Label(label="验证拒绝 (-1204)")
        self.message.set_size_request(360, 22)
        self.message.set_xalign(0.5)
        self.fixed.put(self.message, 30, 288)

        self.thumb_x = 0
        self.piece_x = PIECE_START
        self.gap_x = 0
        self.dragging = False
        self.start_mouse_x = 0
        self.start_thumb_x = 0

        self.reset_timer = 0

        self.reset()
        self.window.hide()

    def show(self):
        self.reset()
        self.window.show_all()
        self.message.hide()
        self.window.present()

    def hide(self):
        self.window.hide()

    def reset(self):
        self.thumb_x = 0
        self.piece_x = PIECE_START
        self.gap_x = (360 - PIECE_SIZE - 24) * 0.72
        self.message.hide()
        self.photo.queue_draw()
        self.track.queue_draw()

    def on_reset_timer(self):
        self.reset_timer = 0
        self.reset()

        return False

    def schedule_reset(self):
        if self.reset_timer:
            GLib.source_remove(self.reset_timer)

        self.reset_timer = GLib.timeout_add(2000, self.on_reset_timer)

    def draw_photo(self, _widget, cr):
        width, height = 360, 180

        gradient = cairo.LinearGradient(0, 0, width, height)
        gradient.add_color_stop_rgb(0, 242 / 255, 148 / 255, 38 / 255)
        gradient.add_color_stop_rgb(1, 26 / 255, 89 / 255, 199 / 255)
        cr.set_source(gradient)
        cr.rectangle(0, 0, width, height)
        cr.fill()

        for index in range(14):
            x = (index * 73) % max(1, width)
            y = (index * 41) % max(1, height)
            red, green, blue = colorsys.hsv_to_rgb((index * 0.11) % 1.0, 0.8, 0.55)
            cr.set_source_rgba(red, green, blue, 0.7)
            cr.save()
            cr.translate(x + 35, y + 25)
            cr.scale(35, 25)
            cr.arc(0, 0, 1, 0, 2 * math.pi)
            cr.restore()
            cr.fill()

        piece_y = (height - PIECE_SIZE) / 2

        cr.set_source_rgb(1, 1, 1)
        plane_path(cr, self.gap_x, piece_y, PIECE_SIZE, PIECE_SIZE)
        cr.fill()

        plane_path(cr, self.piece_x, piece_y, PIECE_SIZE, PIECE_SIZE)
        cr.fill()

    def draw_track(self, _widget, cr):
        width, height = 360, 26

        cr.set_source_rgb(240 / 255, 240 / 255, 240 / 255)
        cr.rectangle(0, 0, width, height)
        cr.fill()

        cr.set_source_rgb(46 / 255, 128 / 255, 242 / 255)
        cr.rectangle(self.thumb_x, 0, THUMB_SIZE, height)
        cr.fill()

        cr.set_source_rgb(1, 1, 1)
        cr.set_line_width(1.5)
        cx = self.thumb_x + THUMB_SIZE / 2
        cy = height / 2
        cr.move_to(cx - 8, cy - 5)
        cr.line_to(cx - 3, cy)
        cr.line_to(cx - 8, cy + 5)
        cr.stroke()

    def on_press(self, _widget, event):
        record("slider-track")

        if event.x < self.thumb_x or event.x > self.thumb_x + THUMB_SIZE:
            return False

        self.dragging = True
        self.start_mouse_x = event.x
        self.start_thumb_x = self.thumb_x

        return True

    def on_motion(self, _widget, event):
        if not self.dragging:
            return False

        travel = 360 - THUMB_SIZE
        nxt = self.start_thumb_x + (event.x - self.start_mouse_x)
        nxt = max(0, min(travel, nxt))
        self.thumb_x = nxt

        piece_travel = 360 - PIECE_SIZE
        if travel > 0:
            self.piece_x = PIECE_START + (self.thumb_x / travel) * piece_travel

        self.track.queue_draw()
        self.photo.queue_draw()

        return True

    def on_release(self, _widget, _event):
        if not self.dragging:
            return False

        self.dragging = False

        if abs(self.piece_x - self.gap_x) <= 12:
            self.hide()

            return True

        self.message.show()
        self.schedule_reset()

        return True


class IconCaptcha:
    def __init__(self):
        self.window = Gtk.Window(title="示例应用")
        self.window.set_wmclass("fixtureapp", "FixtureApp")
        self.window.set_default_size(520, 432)
        self.window.set_resizable(False)

        self.fixed = Gtk.Fixed()
        self.window.add(self.fixed)

        title = Gtk.Label(label="再次点击图标可取消重选")
        title.set_size_request(300, 24)
        title.set_xalign(0)
        self.fixed.put(title, 30, 15)

        self.sequence = Gtk.DrawingArea()
        self.sequence.set_size_request(140, 32)
        accessible_group(self.sequence, "Icon Sequence")
        self.sequence.connect("draw", self.draw_sequence)
        self.fixed.put(self.sequence, 30, 55)

        self.puzzle = Gtk.DrawingArea()
        self.puzzle.set_size_request(460, 220)
        self.puzzle.add_events(Gdk.EventMask.BUTTON_PRESS_MASK)
        accessible_group(self.puzzle, "Puzzle Icons")
        self.puzzle.connect("draw", self.draw_puzzle)
        self.puzzle.connect("button-press-event", self.on_puzzle_press)
        self.fixed.put(self.puzzle, 30, 90)

        self.message = Gtk.Label(label="验证失败")
        self.message.set_size_request(460, 24)
        self.message.set_xalign(0.5)
        self.fixed.put(self.message, 30, 318)

        self.confirm = Gtk.Button(label="确认")
        self.confirm.set_size_request(460, 40)
        accessible(self.confirm, "确认")
        self.confirm.connect("clicked", self.on_confirm)
        self.fixed.put(self.confirm, 30, 350)

        self.selected = []
        self.message_timer = 0

        self.window.hide()

    def show(self):
        self.selected = []
        self.puzzle.queue_draw()
        self.window.show_all()
        self.message.hide()
        self.window.present()

    def hide(self):
        self.window.hide()

    def draw_sequence(self, _widget, cr):
        cr.set_source_rgb(240 / 255, 240 / 255, 240 / 255)
        cr.rectangle(0, 0, 140, 32)
        cr.fill()

        for position, index in enumerate([5, 1, 4]):
            draw_glyph(cr, index, (position * 40 + 2, 2, 28, 28), 30 / 255, 40 / 255, 60 / 255)

    def draw_puzzle(self, _widget, cr):
        width, height = 460, 220

        gradient = cairo.LinearGradient(0, 0, width, height)
        gradient.add_color_stop_rgb(0, 51 / 255, 115 / 255, 204 / 255)
        gradient.add_color_stop_rgb(1, 217 / 255, 166 / 255, 64 / 255)
        cr.set_source(gradient)
        cr.rectangle(0, 0, width, height)
        cr.fill()

        for index, x, y, w, h in ICON_ITEMS:
            cr.set_source_rgb(1, 1, 1)
            cr.arc(x + w / 2, y + h / 2, (w + 16) / 2, 0, 2 * math.pi)
            cr.fill()

            draw_glyph(cr, index, (x, y, w, h), 30 / 255, 40 / 255, 60 / 255)

            if index in self.selected:
                draw_badge(cr, self.selected.index(index), (x, y, w, h))

    def on_puzzle_press(self, _widget, event):
        for index, x, y, w, h in ICON_ITEMS:
            if event.x < x - 8 or event.x > x + w + 8:
                continue
            if event.y < y - 8 or event.y > y + h + 8:
                continue

            if index in self.selected:
                self.selected.remove(index)
            else:
                self.selected.append(index)

            self.puzzle.queue_draw()

            return True

        return False

    def on_confirm(self, _button):
        if self.selected == [5, 1, 4]:
            self.hide()

            return

        self.message.show()
        self.selected = []
        self.puzzle.queue_draw()

        if self.message_timer:
            GLib.source_remove(self.message_timer)

        self.message_timer = GLib.timeout_add(1200, self.hide_message)

    def hide_message(self):
        self.message_timer = 0
        self.message.hide()

        return False


class Fixture:
    def __init__(self, title, same_title):
        self.window = Gtk.Window(title=title)
        self.window.set_default_size(480, 320)
        self.window.set_resizable(False)
        self.window.set_wmclass("fixtureapp", "FixtureApp")
        self.window.connect("button-press-event", self.on_main_click)

        self.fixed = Gtk.Fixed()
        self.window.add(self.fixed)

        self.name = Gtk.Entry()
        self.name.set_size_request(240, 30)
        accessible(self.name, "Name")
        self.fixed.put(self.name, 20, 20)

        self.save = Gtk.Button(label="Save")
        self.save.set_size_request(110, 34)
        self.save.connect("clicked", lambda _button: self.on_save())
        self.fixed.put(self.save, 20, 60)

        self.danger = Gtk.Button(label="Delete")
        self.danger.set_size_request(120, 34)
        self.danger.connect("clicked", lambda _button: record("danger"))
        self.fixed.put(self.danger, 145, 60)

        self.right = Gtk.Button(label="Right Click")
        self.right.set_size_request(140, 32)
        self.right.add_events(Gdk.EventMask.BUTTON_PRESS_MASK)
        self.right.connect("button-press-event", self.on_right_click)
        self.fixed.put(self.right, 280, 20)

        self.captcha = Gtk.Button(label="Captcha")
        self.captcha.set_size_request(120, 34)
        self.captcha.connect("clicked", lambda _button: self.slider.show())
        self.fixed.put(self.captcha, 280, 60)

        self.canvas = Gtk.DrawingArea()
        self.canvas.set_size_request(440, 140)
        self.canvas.add_events(Gdk.EventMask.BUTTON_PRESS_MASK)
        accessible_group(self.canvas, "Canvas")
        self.canvas.connect("draw", self.draw_canvas)
        self.canvas.connect("button-press-event", self.on_canvas_click)
        self.fixed.put(self.canvas, 20, 160)

        slider_title = title if same_title else "请完成拼图验证"

        self.slider = SliderCaptcha(slider_title)
        self.icons = IconCaptcha()

    def on_main_click(self, _widget, event):
        if event.window == self.window.get_window():
            record("main-click")

        return False

    def on_canvas_click(self, _widget, _event):
        record("main-click")

        return True

    def on_save(self):
        record("save")
        record("name:" + self.name.get_text())

    def on_right_click(self, _widget, event):
        if event.button == 3:
            record("right")

            return True

        return False

    def draw_canvas(self, _widget, cr):
        cr.set_source_rgb(40 / 255, 100 / 255, 220 / 255)
        cr.rectangle(0, 0, 440, 140)
        cr.fill()


def parse_args(argv):
    flags = {
        "captcha": False,
        "icon": False,
        "same_title": False,
        "title": os.environ.get("FIXTURE_TITLE", "Computer Fixture"),
    }

    index = 1
    while index < len(argv):
        arg = argv[index]
        if arg == "--captcha":
            flags["captcha"] = True
        elif arg == "--icon-captcha":
            flags["icon"] = True
        elif arg == "--same-title":
            flags["same_title"] = True
        elif arg == "--title" and index + 1 < len(argv):
            index += 1
            flags["title"] = argv[index]
        index += 1

    return flags


def show_once(callback):
    def run():
        callback()

        return False

    GLib.timeout_add(200, run)


def main():
    flags = parse_args(sys.argv)
    fixture = Fixture(flags["title"], flags["same_title"])

    fixture.window.show_all()
    fixture.window.present()

    if flags["captcha"]:
        show_once(fixture.slider.show)

    if flags["icon"]:
        show_once(fixture.icons.show)

    fixture.window.connect("destroy", Gtk.main_quit)
    Gtk.main()


if __name__ == "__main__":
    main()
