"""Generate the gpix application icon (4-petal pinwheel + center lens).

Outputs multi-resolution .ico files to gui/app.ico and gui/winres/app.ico,
plus gui/app.png.
"""

import os
from PIL import Image, ImageDraw

RED = (234, 67, 53, 255)       # #EA4335
BLUE = (66, 133, 244, 255)     # #4285F4
GREEN = (52, 168, 83, 255)     # #34A853
YELLOW = (251, 188, 4, 255)    # #FBBC04
WHITE = (255, 255, 255, 255)
CORE_BLUE = (11, 87, 208, 255) # #0B57D0

SIZE = 1024  # supersampled


def draw_petal(base: Image.Image, color: tuple[int, int, int, int], angle: int) -> None:
    """Draw one rounded teardrop petal in the top quadrant, then rotate."""
    layer = Image.new("RGBA", (SIZE, SIZE), (0, 0, 0, 0))
    d = ImageDraw.Draw(layer)
    cx = SIZE // 2
    cy = SIZE // 2
    # Rounded blade extending from center upward and slightly right.
    pad = int(SIZE * 0.08)
    w = int(SIZE * 0.34)
    r = w // 2
    # Main vertical pill + right-side lobe
    d.rounded_rectangle((cx - int(SIZE * 0.13), pad, cx + int(SIZE * 0.21), cy), radius=r, fill=color)
    # Square off the inner corner at center so adjacent petals meet cleanly
    d.rectangle((cx, cy - int(SIZE * 0.18), cx + int(SIZE * 0.21), cy), fill=color)
    if angle != 0:
        layer = layer.rotate(-angle, resample=Image.BICUBIC)
    base.alpha_composite(layer)


def build() -> Image.Image:
    img = Image.new("RGBA", (SIZE, SIZE), (0, 0, 0, 0))

    # 4-petal pinwheel matching IconGpixLogo
    draw_petal(img, RED, 0)
    draw_petal(img, BLUE, 90)
    draw_petal(img, GREEN, 180)
    draw_petal(img, YELLOW, 270)

    # Center aperture lens ring
    d = ImageDraw.Draw(img)
    cx = cy = SIZE // 2
    outer_r = int(SIZE * 0.135)
    inner_r = int(SIZE * 0.068)
    d.ellipse((cx - outer_r, cy - outer_r, cx + outer_r, cy + outer_r), fill=WHITE)
    d.ellipse((cx - inner_r, cy - inner_r, cx + inner_r, cy + inner_r), fill=CORE_BLUE)

    return img


def main():
    repo_root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    gui_dir = os.path.join(repo_root, "gui")
    winres_dir = os.path.join(gui_dir, "winres")
    os.makedirs(gui_dir, exist_ok=True)
    os.makedirs(winres_dir, exist_ok=True)

    img = build()

    sizes = [16, 24, 32, 48, 64, 128, 256]
    frames = [img.resize((s, s), Image.LANCZOS) for s in sizes]

    for ico_path in (os.path.join(gui_dir, "app.ico"), os.path.join(winres_dir, "app.ico")):
        frames[-1].save(
            ico_path,
            format="ICO",
            sizes=[(s, s) for s in sizes],
            append_images=frames[:-1],
        )
        print("wrote", ico_path, os.path.getsize(ico_path), "bytes")

    png_path = os.path.join(gui_dir, "app.png")
    img.resize((256, 256), Image.LANCZOS).save(png_path, format="PNG")
    print("wrote", png_path, os.path.getsize(png_path), "bytes")


if __name__ == "__main__":
    main()
