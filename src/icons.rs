//! Icons drawn directly with native egui geometry.
use egui::{
    epaint::CubicBezierShape, pos2, vec2, Color32, Painter, Pos2, Rect, Rounding, Shape, Stroke,
};

fn s(c: Color32) -> Stroke {
    Stroke::new(1.3_f32, c)
}

pub fn chevron(p: &Painter, c: Pos2, open: bool, col: Color32) {
    let pts = if open {
        vec![
            pos2(c.x - 3.0, c.y - 1.5),
            pos2(c.x, c.y + 1.5),
            pos2(c.x + 3.0, c.y - 1.5),
        ]
    } else {
        vec![
            pos2(c.x - 1.5, c.y - 3.0),
            pos2(c.x + 1.5, c.y),
            pos2(c.x - 1.5, c.y + 3.0),
        ]
    };
    p.add(Shape::line(pts, s(col)));
}

pub fn folder(p: &Painter, c: Pos2, col: Color32) {
    let body = Rect::from_center_size(c + vec2(0.0, 0.8), vec2(12.0, 8.5));
    p.rect_stroke(body, Rounding::same(1.5), s(col));
    p.line_segment(
        [
            pos2(body.left() + 1.0, body.top()),
            pos2(body.left() + 1.0, body.top() - 1.8),
        ],
        s(col),
    );
    p.line_segment(
        [
            pos2(body.left() + 1.0, body.top() - 1.8),
            pos2(body.left() + 5.0, body.top() - 1.8),
        ],
        s(col),
    );
}

pub fn file(p: &Painter, c: Pos2, col: Color32) {
    let r = Rect::from_center_size(c, vec2(8.5, 11.0));
    p.rect_stroke(r, Rounding::same(1.5), s(col));
    p.line_segment(
        [
            pos2(r.left() + 2.2, c.y - 1.0),
            pos2(r.right() - 2.2, c.y - 1.0),
        ],
        Stroke::new(1.0_f32, col),
    );
    p.line_segment(
        [
            pos2(r.left() + 2.2, c.y + 1.8),
            pos2(r.right() - 2.2, c.y + 1.8),
        ],
        Stroke::new(1.0_f32, col),
    );
}

pub fn laptop(p: &Painter, c: Pos2, col: Color32) {
    let scr = Rect::from_center_size(c + vec2(0.0, -1.2), vec2(10.0, 7.0));
    p.rect_stroke(scr, Rounding::same(1.2), s(col));
    p.line_segment(
        [
            pos2(c.x - 6.5, scr.bottom() + 2.2),
            pos2(c.x + 6.5, scr.bottom() + 2.2),
        ],
        s(col),
    );
}

pub fn server(p: &Painter, c: Pos2, col: Color32) {
    for dy in [-2.6, 2.6] {
        let r = Rect::from_center_size(c + vec2(0.0, dy), vec2(11.0, 4.6));
        p.rect_stroke(r, Rounding::same(1.2), s(col));
        p.circle_filled(pos2(r.left() + 2.4, r.center().y), 0.9, col);
    }
}

pub fn prompt(p: &Painter, c: Pos2, col: Color32) {
    p.add(Shape::line(
        vec![
            pos2(c.x - 5.0, c.y - 3.0),
            pos2(c.x - 2.0, c.y),
            pos2(c.x - 5.0, c.y + 3.0),
        ],
        s(col),
    ));
    p.line_segment([pos2(c.x, c.y + 3.2), pos2(c.x + 5.0, c.y + 3.2)], s(col));
}

pub fn plus(p: &Painter, c: Pos2, r: f32, col: Color32) {
    p.line_segment([pos2(c.x - r, c.y), pos2(c.x + r, c.y)], s(col));
    p.line_segment([pos2(c.x, c.y - r), pos2(c.x, c.y + r)], s(col));
}

pub fn cross(p: &Painter, c: Pos2, r: f32, col: Color32) {
    p.line_segment([pos2(c.x - r, c.y - r), pos2(c.x + r, c.y + r)], s(col));
    p.line_segment([pos2(c.x - r, c.y + r), pos2(c.x + r, c.y - r)], s(col));
}

pub fn more(p: &Painter, c: Pos2, col: Color32) {
    for dx in [-4.0, 0.0, 4.0] {
        p.circle_filled(c + vec2(dx, 0.0), 1.25, col);
    }
}

pub fn minimize(p: &Painter, c: Pos2, col: Color32) {
    p.line_segment(
        [pos2(c.x - 5.0, c.y), pos2(c.x + 5.0, c.y)],
        Stroke::new(1.0_f32, col),
    );
}

pub fn maximize(p: &Painter, c: Pos2, restored: bool, col: Color32) {
    if restored {
        p.rect_stroke(
            Rect::from_center_size(c, vec2(9.0, 9.0)),
            Rounding::same(1.0),
            Stroke::new(1.0_f32, col),
        );
    } else {
        p.rect_stroke(
            Rect::from_center_size(c + vec2(-1.2, 1.2), vec2(7.5, 7.5)),
            Rounding::same(1.0),
            Stroke::new(1.0_f32, col),
        );
        p.add(Shape::line(
            vec![
                pos2(c.x - 2.4, c.y - 3.6),
                pos2(c.x + 3.6, c.y - 3.6),
                pos2(c.x + 3.6, c.y + 2.4),
            ],
            Stroke::new(1.0_f32, col),
        ));
    }
}

pub fn split(p: &Painter, c: Pos2, col: Color32) {
    let r = Rect::from_center_size(c, vec2(13.0, 10.0));
    p.rect_stroke(r, Rounding::same(2.0), s(col));
    p.line_segment(
        [pos2(c.x + 1.0, r.top()), pos2(c.x + 1.0, r.bottom())],
        s(col),
    );
}

pub fn up(p: &Painter, c: Pos2, col: Color32) {
    p.line_segment([pos2(c.x, c.y + 4.5), pos2(c.x, c.y - 4.0)], s(col));
    p.add(Shape::line(
        vec![
            pos2(c.x - 3.5, c.y - 0.5),
            pos2(c.x, c.y - 4.0),
            pos2(c.x + 3.5, c.y - 0.5),
        ],
        s(col),
    ));
}

pub fn refresh(p: &Painter, c: Pos2, col: Color32) {
    let r = 4.5;
    let pts: Vec<Pos2> = (0..=20)
        .map(|i| {
            let a = 0.6 + (i as f32 / 20.0) * 5.0;
            pos2(c.x + r * a.cos(), c.y + r * a.sin())
        })
        .collect();
    let end = *pts.last().unwrap();
    p.add(Shape::line(pts, s(col)));
    p.add(Shape::line(
        vec![
            pos2(end.x - 2.8, end.y - 0.6),
            end,
            pos2(end.x - 0.2, end.y + 2.8),
        ],
        s(col),
    ));
}

pub fn gear(p: &Painter, c: Pos2, col: Color32) {
    p.circle_stroke(c, 4.0, Stroke::new(1.25_f32, col));
    p.circle_stroke(c, 1.4, Stroke::new(1.1_f32, col));
    for i in 0..8 {
        let a = i as f32 * std::f32::consts::TAU / 8.0;
        let dir = vec2(a.cos(), a.sin());
        p.line_segment([c + dir * 4.5, c + dir * 6.0], Stroke::new(1.25_f32, col));
    }
}

pub fn dot(p: &Painter, c: Pos2, r: f32, col: Color32) {
    p.circle_filled(c, r, col);
}

/// Inlined from the supplied cf-icon-svg information mark.
pub fn info(p: &Painter, c: Pos2, col: Color32) {
    p.circle_stroke(c, 5.4, Stroke::new(1.25_f32, col));
    p.circle_filled(c + vec2(0.0, -2.5), 0.8, col);
    p.line_segment(
        [c + vec2(0.0, -0.2), c + vec2(0.0, 3.0)],
        Stroke::new(1.5_f32, col),
    );
}

/// Inlined rendition of powershell-svgrepo-com.svg.
pub fn powershell(p: &Painter, c: Pos2, col: Color32) {
    p.add(Shape::closed_line(
        vec![
            c + vec2(-5.6, -4.7),
            c + vec2(6.0, -4.7),
            c + vec2(4.3, 4.7),
            c + vec2(-6.0, 4.7),
        ],
        Stroke::new(1.35_f32, col),
    ));
    p.add(Shape::line(
        vec![
            c + vec2(-3.0, -2.7),
            c + vec2(0.3, -0.1),
            c + vec2(-3.4, 2.6),
        ],
        Stroke::new(1.6_f32, col),
    ));
    p.line_segment(
        [c + vec2(0.5, 2.7), c + vec2(3.4, 2.7)],
        Stroke::new(1.45_f32, col),
    );
}

/// Inlined rendition of the supplied bash.svg terminal and dollar prompt.
pub fn bash(p: &Painter, c: Pos2, col: Color32) {
    let frame = Rect::from_center_size(c, vec2(12.0, 11.0));
    p.rect_stroke(frame, Rounding::same(2.2), Stroke::new(1.25_f32, col));
    p.add(Shape::line(
        vec![
            c + vec2(-2.6, -2.5),
            c + vec2(-4.0, -3.0),
            c + vec2(-4.6, -1.5),
            c + vec2(-2.7, -0.3),
            c + vec2(-3.1, 1.5),
            c + vec2(-4.8, 1.0),
        ],
        Stroke::new(1.15_f32, col),
    ));
    p.line_segment(
        [c + vec2(-3.6, -3.8), c + vec2(-3.6, 2.4)],
        Stroke::new(1.0_f32, col),
    );
    p.line_segment(
        [c + vec2(0.1, 2.0), c + vec2(3.7, 2.0)],
        Stroke::new(1.3_f32, col),
    );
}

/// Line-art penguin for WSL, drawn to match the rest of the set.
pub fn wsl(p: &Painter, c: Pos2, col: Color32) {
    let st = s(col);
    // Body: an open U so the head reads separately at small sizes.
    p.add(Shape::line(
        arc(
            c + vec2(0.0, 1.4),
            4.8,
            5.2,
            -0.45,
            std::f32::consts::PI + 0.45,
        ),
        st,
    ));
    // Head.
    p.circle_stroke(c + vec2(0.0, -4.4), 3.1, st);
    p.circle_filled(c + vec2(-1.1, -5.0), 0.6, col);
    p.circle_filled(c + vec2(1.1, -5.0), 0.6, col);
    p.add(Shape::convex_polygon(
        vec![
            c + vec2(-1.2, -3.8),
            c + vec2(1.2, -3.8),
            c + vec2(0.0, -2.4),
        ],
        col,
        Stroke::NONE,
    ));
    // Flippers and feet.
    for sx in [-1.0_f32, 1.0] {
        p.line_segment(
            [c + vec2(sx * 4.5, -0.2), c + vec2(sx * 6.1, 3.4)],
            Stroke::new(1.2_f32, col),
        );
        p.line_segment(
            [c + vec2(sx * 1.7, 6.5), c + vec2(sx * 3.7, 7.6)],
            Stroke::new(1.2_f32, col),
        );
    }
}


pub fn github(p: &Painter, c: Pos2, col: Color32) {
    const VERTICES: &[[f32; 2]] = &[
        [0.0, -8.993],
        [0.92, -8.946],
        [1.814, -8.806],
        [2.676, -8.578],
        [3.503, -8.268],
        [4.29, -7.88],
        [5.032, -7.417],
        [5.725, -6.886],
        [6.364, -6.291],
        [6.945, -5.635],
        [7.463, -4.925],
        [7.914, -4.164],
        [8.293, -3.358],
        [8.595, -2.51],
        [8.817, -1.625],
        [8.954, -0.709],
        [9.0, 0.234],
        [8.97, 0.991],
        [8.882, 1.731],
        [8.739, 2.451],
        [8.542, 3.15],
        [8.294, 3.825],
        [7.997, 4.474],
        [7.653, 5.094],
        [7.265, 5.683],
        [6.836, 6.238],
        [6.367, 6.757],
        [5.86, 7.239],
        [5.319, 7.68],
        [4.745, 8.077],
        [4.141, 8.43],
        [3.508, 8.735],
        [2.85, 8.99],
        [2.561, 8.993],
        [2.37, 8.894],
        [2.264, 8.732],
        [2.232, 8.547],
        [2.243, 6.014],
        [2.193, 5.425],
        [2.058, 4.945],
        [1.863, 4.573],
        [1.632, 4.306],
        [2.384, 4.19],
        [3.119, 3.997],
        [3.813, 3.699],
        [4.438, 3.273],
        [4.97, 2.691],
        [5.192, 2.333],
        [5.382, 1.927],
        [5.534, 1.47],
        [5.648, 0.957],
        [5.742, -0.247],
        [5.678, -0.968],
        [5.495, -1.621],
        [5.204, -2.206],
        [4.815, -2.724],
        [4.91, -3.025],
        [4.99, -3.556],
        [4.961, -4.282],
        [4.875, -4.706],
        [4.727, -5.167],
        [4.582, -5.187],
        [4.135, -5.141],
        [3.366, -4.872],
        [2.854, -4.604],
        [2.254, -4.221],
        [1.144, -4.451],
        [0.0, -4.531],
        [-1.144, -4.451],
        [-2.253, -4.221],
        [-2.853, -4.604],
        [-3.365, -4.872],
        [-4.136, -5.141],
        [-4.584, -5.187],
        [-4.729, -5.167],
        [-4.876, -4.706],
        [-4.961, -4.282],
        [-4.99, -3.556],
        [-4.91, -3.025],
        [-4.816, -2.724],
        [-5.203, -2.206],
        [-5.495, -1.621],
        [-5.679, -0.968],
        [-5.743, -0.247],
        [-5.649, 0.954],
        [-5.536, 1.467],
        [-5.383, 1.924],
        [-5.194, 2.33],
        [-4.973, 2.688],
        [-4.442, 3.271],
        [-3.818, 3.7],
        [-3.126, 3.999],
        [-2.393, 4.195],
        [-1.643, 4.313],
        [-1.829, 4.519],
        [-1.994, 4.793],
        [-2.127, 5.135],
        [-2.214, 5.547],
        [-2.727, 5.725],
        [-3.056, 5.78],
        [-3.415, 5.781],
        [-3.787, 5.705],
        [-4.157, 5.528],
        [-4.511, 5.228],
        [-4.833, 4.78],
        [-4.922, 4.641],
        [-5.184, 4.329],
        [-5.616, 4.005],
        [-5.894, 3.888],
        [-6.213, 3.829],
        [-6.337, 3.836],
        [-6.549, 3.895],
        [-6.613, 3.961],
        [-6.609, 4.061],
        [-6.506, 4.201],
        [-6.274, 4.39],
        [-6.175, 4.451],
        [-5.928, 4.665],
        [-5.604, 5.079],
        [-5.275, 5.74],
        [-5.153, 5.988],
        [-4.976, 6.231],
        [-4.698, 6.493],
        [-4.302, 6.729],
        [-3.773, 6.894],
        [-3.092, 6.942],
        [-2.243, 6.829],
        [-2.23, 8.547],
        [-2.263, 8.731],
        [-2.369, 8.892],
        [-2.559, 8.992],
        [-2.845, 8.99],
        [-3.503, 8.736],
        [-4.136, 8.431],
        [-4.741, 8.079],
        [-5.316, 7.681],
        [-5.857, 7.24],
        [-6.364, 6.759],
        [-6.834, 6.239],
        [-7.264, 5.684],
        [-7.652, 5.095],
        [-7.996, 4.475],
        [-8.293, 3.826],
        [-8.541, 3.151],
        [-8.738, 2.452],
        [-8.882, 1.731],
        [-8.97, 0.991],
        [-9.0, 0.234],
        [-8.954, -0.709],
        [-8.817, -1.625],
        [-8.595, -2.51],
        [-8.293, -3.358],
        [-7.914, -4.164],
        [-7.463, -4.925],
        [-6.945, -5.635],
        [-6.364, -6.291],
        [-5.725, -6.886],
        [-5.032, -7.417],
        [-4.29, -7.88],
        [-3.503, -8.268],
        [-2.676, -8.578],
        [-1.814, -8.806],
        [-0.92, -8.946],
    ];
    const INDICES: &[u32] = &[
        161, 162, 0, 0, 1, 2, 2, 3, 4, 4, 5, 6, 6, 7, 8, 8, 9, 10, 10, 11, 12, 12, 13, 14, 14, 15,
        16, 16, 17, 18, 18, 19, 20, 20, 21, 22, 22, 23, 24, 24, 25, 26, 26, 27, 28, 28, 29, 30, 30,
        31, 32, 32, 33, 34, 34, 35, 36, 40, 41, 42, 54, 55, 56, 64, 65, 66, 68, 69, 70, 78, 79, 80,
        92, 93, 94, 96, 97, 98, 98, 99, 100, 100, 101, 102, 102, 103, 104, 115, 116, 117, 117, 118,
        119, 125, 126, 127, 127, 128, 129, 129, 130, 131, 131, 132, 133, 133, 134, 135, 135, 136,
        137, 137, 138, 139, 139, 140, 141, 141, 142, 143, 143, 144, 145, 145, 146, 147, 147, 148,
        149, 149, 150, 151, 151, 152, 153, 153, 154, 155, 155, 156, 157, 157, 158, 159, 159, 160,
        161, 161, 0, 2, 2, 4, 6, 6, 8, 10, 10, 12, 14, 14, 16, 18, 18, 20, 22, 22, 24, 26, 26, 28,
        30, 30, 32, 34, 34, 36, 37, 39, 40, 42, 53, 54, 56, 63, 64, 66, 67, 68, 70, 77, 78, 80, 91,
        92, 94, 95, 96, 98, 98, 100, 102, 102, 104, 105, 115, 117, 119, 124, 125, 127, 127, 129,
        131, 131, 133, 135, 135, 137, 139, 139, 141, 143, 143, 145, 147, 147, 149, 151, 151, 153,
        155, 155, 157, 159, 159, 161, 2, 2, 6, 10, 10, 14, 18, 18, 22, 26, 26, 30, 34, 38, 39, 42,
        53, 56, 57, 62, 63, 66, 67, 70, 71, 76, 77, 80, 91, 94, 95, 95, 98, 102, 102, 105, 106,
        114, 115, 119, 123, 124, 127, 127, 131, 135, 135, 139, 143, 143, 147, 151, 151, 155, 159,
        159, 2, 10, 10, 18, 26, 26, 34, 37, 37, 38, 42, 52, 53, 57, 62, 66, 67, 67, 71, 72, 76, 80,
        81, 90, 91, 95, 95, 102, 106, 114, 119, 120, 122, 123, 127, 143, 151, 159, 26, 37, 42, 52,
        57, 58, 62, 67, 72, 75, 76, 81, 90, 95, 106, 114, 120, 121, 122, 127, 135, 26, 42, 43, 52,
        58, 59, 61, 62, 72, 75, 81, 82, 89, 90, 106, 121, 122, 135, 26, 43, 44, 61, 72, 73, 88, 89,
        106, 114, 121, 135, 26, 44, 45, 87, 88, 106, 113, 114, 135, 26, 45, 46, 86, 87, 106, 113,
        135, 143, 26, 46, 47, 85, 86, 106, 112, 113, 143, 26, 47, 48, 84, 85, 106, 111, 112, 143,
        26, 48, 49, 84, 106, 107, 110, 111, 143, 10, 26, 49, 83, 84, 107, 109, 110, 143, 10, 49,
        50, 83, 107, 108, 108, 109, 143, 10, 50, 51, 83, 108, 143, 10, 51, 52, 82, 83, 143, 10, 52,
        59, 75, 82, 143, 10, 59, 60, 74, 75, 143, 159, 10, 60, 74, 143, 159, 159, 60, 61, 73, 74,
        159, 159, 61, 73,
    ];
    const CONTOURS: &[usize] = &[163];
    native_mesh(p, c, col, VERTICES, INDICES, CONTOURS);
}

/// Globe drawn with native ellipses and latitude lines.
pub fn browser(p: &Painter, c: Pos2, col: Color32) {
    let stroke = Stroke::new(1.3_f32, col);
    p.circle_stroke(c, 8.4, stroke);
    p.add(Shape::ellipse_stroke(c, vec2(3.4, 8.4), stroke));
    for y in [-2.7, 2.7] {
        p.line_segment([c + vec2(-7.6, y), c + vec2(7.6, y)], stroke);
    }
}

/// OpenTerm's native title-bar logo.
pub fn openterm(p: &Painter, c: Pos2) {
    p.rect(
        Rect::from_center_size(c, vec2(22.0, 22.0)),
        Rounding::same(5.2),
        Color32::from_rgb(20, 23, 27),
        Stroke::new(1.0_f32, Color32::from_rgb(48, 54, 61)),
    );
    prompt(p, c, Color32::from_rgb(244, 246, 248));
}

/// Fill the supplied triangulated contours, then antialias their boundaries.
fn native_mesh(
    p: &Painter,
    c: Pos2,
    col: Color32,
    points: &[[f32; 2]],
    indices: &[u32],
    contour_ends: &[usize],
) {
    let mesh = egui::Mesh {
        vertices: points
            .iter()
            .map(|&[x, y]| egui::epaint::Vertex {
                pos: c + vec2(x, y),
                uv: egui::epaint::WHITE_UV,
                color: col,
            })
            .collect(),
        indices: indices.to_vec(),
        ..Default::default()
    };
    p.add(Shape::mesh(mesh));
    let mut start = 0;
    for &end in contour_ends {
        p.add(Shape::closed_line(
            points[start..end]
                .iter()
                .map(|&[x, y]| c + vec2(x, y))
                .collect(),
            Stroke::new(0.35_f32, col),
        ));
        start = end;
    }
}

/// Inlined rendition of the supplied cmd.svg terminal window.
pub fn cmd(p: &Painter, c: Pos2, col: Color32) {
    let frame = Rect::from_center_size(c, vec2(12.0, 10.0));
    p.rect_stroke(frame, Rounding::same(2.0), Stroke::new(1.25_f32, col));
    p.add(Shape::line(
        vec![
            c + vec2(-3.5, -2.2),
            c + vec2(-1.2, 0.0),
            c + vec2(-3.5, 2.2),
        ],
        Stroke::new(1.35_f32, col),
    ));
    p.line_segment(
        [c + vec2(0.2, 2.1), c + vec2(3.3, 2.1)],
        Stroke::new(1.35_f32, col),
    );
}

/// Native egui renditions of the supplied Windows, Linux and macOS SVGs.
/// Keeping these paths in Rust means the status icon works without filesystem
/// assets on every platform OpenTerm ships on.
pub fn platform(p: &Painter, c: Pos2, name: &str, col: Color32) {
    let name = name.to_ascii_lowercase();
    if name.contains("windows") || name.contains("mingw") || name.contains("cygwin") {
        windows(p, c, col);
    } else if name.contains("darwin") || name.contains("macos") || name.contains("mac os") {
        macos(p, c, col);
    } else if name.contains("linux") {
        linux(p, c, col);
    } else {
        unknown(p, c, col);
    }
}

/// Question-mark icon scaled directly from the supplied 128×128 SVG path.
pub fn unknown(p: &Painter, c: Pos2, col: Color32) {
    let point = |x: f32, y: f32| c + vec2((x - 64.0) * 0.11, (y - 64.0) * 0.11);
    let stroke = Stroke::new(1.32_f32, col);
    for points in [
        [
            point(39.0, 43.0),
            point(39.0, 28.0),
            point(50.0, 18.0),
            point(65.0, 18.0),
        ],
        [
            point(65.0, 18.0),
            point(80.0, 18.0),
            point(91.0, 28.0),
            point(91.0, 42.0),
        ],
        [
            point(91.0, 42.0),
            point(91.0, 54.0),
            point(84.0, 60.0),
            point(73.0, 67.0),
        ],
        [
            point(73.0, 67.0),
            point(65.0, 72.0),
            point(64.0, 76.0),
            point(64.0, 84.0),
        ],
    ] {
        p.add(Shape::CubicBezier(CubicBezierShape::from_points_stroke(
            points,
            false,
            Color32::TRANSPARENT,
            stroke,
        )));
    }
    // Match the SVG's rounded stroke caps and lower dot.
    p.circle_filled(point(39.0, 43.0), 0.66, col);
    p.circle_filled(point(64.0, 84.0), 0.66, col);
    p.circle_filled(point(64.0, 106.0), 0.77, col);
}

fn windows(p: &Painter, c: Pos2, col: Color32) {
    // Four skewed panes from windows-174-svgrepo-com.svg.
    let gap = 0.7;
    let x0 = c.x - 5.5;
    let x1 = c.x - gap / 2.0;
    let x2 = c.x + gap / 2.0;
    let x3 = c.x + 5.5;
    let top_l = c.y - 4.2;
    let top_r = c.y - 5.4;
    let bot_l = c.y + 4.2;
    let bot_r = c.y + 5.4;
    for points in [
        vec![
            pos2(x0, top_l),
            pos2(x1, c.y - 4.8),
            pos2(x1, c.y - gap / 2.0),
            pos2(x0, c.y - gap / 2.0),
        ],
        vec![
            pos2(x2, c.y - 4.9),
            pos2(x3, top_r),
            pos2(x3, c.y - gap / 2.0),
            pos2(x2, c.y - gap / 2.0),
        ],
        vec![
            pos2(x0, c.y + gap / 2.0),
            pos2(x1, c.y + gap / 2.0),
            pos2(x1, c.y + 4.8),
            pos2(x0, bot_l),
        ],
        vec![
            pos2(x2, c.y + gap / 2.0),
            pos2(x3, c.y + gap / 2.0),
            pos2(x3, bot_r),
            pos2(x2, c.y + 4.9),
        ],
    ] {
        p.add(Shape::convex_polygon(points, col, Stroke::NONE));
    }
}

fn linux(p: &Painter, c: Pos2, col: Color32) {
    // Compact Tux silhouette based on linux-svgrepo-com.svg.
    p.add(Shape::convex_polygon(
        vec![
            pos2(c.x - 4.0, c.y + 4.7),
            pos2(c.x - 3.0, c.y - 1.8),
            pos2(c.x - 1.8, c.y - 4.8),
            pos2(c.x, c.y - 5.5),
            pos2(c.x + 1.8, c.y - 4.8),
            pos2(c.x + 3.0, c.y - 1.8),
            pos2(c.x + 4.0, c.y + 4.7),
        ],
        col,
        Stroke::NONE,
    ));
    let cut = Color32::from_rgba_unmultiplied(0, 0, 0, 150);
    p.add(Shape::ellipse_filled(
        c + vec2(0.0, 1.7),
        vec2(2.4, 3.0),
        cut,
    ));
    p.circle_filled(c + vec2(-1.1, -2.7), 0.65, cut);
    p.circle_filled(c + vec2(1.1, -2.7), 0.65, cut);
    p.line_segment(
        [c + vec2(-4.8, 5.1), c + vec2(-0.8, 4.4)],
        Stroke::new(1.5_f32, col),
    );
    p.line_segment(
        [c + vec2(0.8, 4.4), c + vec2(4.8, 5.1)],
        Stroke::new(1.5_f32, col),
    );
}

fn macos(p: &Painter, c: Pos2, col: Color32) {
    // Finder face distilled from macos-svgrepo-com.svg.
    let r = Rect::from_center_size(c, vec2(11.0, 11.0));
    p.rect_stroke(r, Rounding::same(2.2), Stroke::new(1.2_f32, col));
    p.line_segment(
        [pos2(c.x, r.top()), pos2(c.x - 0.7, c.y + 1.5)],
        Stroke::new(1.0_f32, col),
    );
    p.circle_filled(c + vec2(-2.0, -1.6), 0.65, col);
    p.circle_filled(c + vec2(2.0, -1.6), 0.65, col);
    p.add(Shape::line(
        vec![
            c + vec2(-2.9, 2.0),
            c + vec2(-1.3, 3.0),
            c + vec2(1.4, 3.0),
            c + vec2(3.0, 1.7),
        ],
        Stroke::new(1.0_f32, col),
    ));
}

// ---------------------------------------------------------------------------
// Connection-type marks. All drawn on the same 18x18 box with the same stroke
// weight so the protocol grid reads as one set.
// ---------------------------------------------------------------------------

/// Polyline approximation of an elliptical arc, angles in radians (y grows down).
fn arc(c: Pos2, rx: f32, ry: f32, a0: f32, a1: f32) -> Vec<Pos2> {
    const N: usize = 16;
    (0..=N)
        .map(|i| {
            let t = a0 + (a1 - a0) * (i as f32) / (N as f32);
            pos2(c.x + rx * t.cos(), c.y + ry * t.sin())
        })
        .collect()
}

/// Rounded screen/window body shared by the terminal and display marks.
fn screen(p: &Painter, c: Pos2, w: f32, h: f32, col: Color32) -> Rect {
    let r = Rect::from_center_size(c, vec2(w, h));
    p.rect_stroke(r, Rounding::same(1.8), s(col));
    r
}

/// Small `>_` set inside a window.
fn mini_prompt(p: &Painter, c: Pos2, col: Color32) {
    let st = Stroke::new(1.15_f32, col);
    p.add(Shape::line(
        vec![
            pos2(c.x - 2.8, c.y - 2.2),
            pos2(c.x - 0.6, c.y),
            pos2(c.x - 2.8, c.y + 2.2),
        ],
        st,
    ));
    p.line_segment([pos2(c.x + 0.8, c.y + 2.3), pos2(c.x + 3.3, c.y + 2.3)], st);
}

/// Monitor on a stand, used by the remote-display marks.
fn monitor(p: &Painter, c: Pos2, col: Color32) -> Rect {
    let scr = screen(p, c + vec2(0.0, -1.6), 16.0, 11.0, col);
    p.line_segment(
        [
            pos2(c.x, scr.bottom()),
            pos2(c.x, scr.bottom() + 2.4),
        ],
        s(col),
    );
    p.line_segment(
        [
            pos2(c.x - 3.8, scr.bottom() + 2.4),
            pos2(c.x + 3.8, scr.bottom() + 2.4),
        ],
        s(col),
    );
    scr
}

/// Padlock with a prompt inside: secure shell.
pub fn ssh(p: &Painter, c: Pos2, col: Color32) {
    let body = Rect::from_center_size(c + vec2(0.0, 3.0), vec2(14.0, 10.4));
    p.rect_stroke(body, Rounding::same(2.2), s(col));
    p.add(Shape::line(
        arc(
            pos2(c.x, body.top() + 0.4),
            4.3,
            4.8,
            std::f32::consts::PI,
            std::f32::consts::TAU,
        ),
        s(col),
    ));
    mini_prompt(p, body.center(), col);
}

/// Plain terminal window: an unencrypted remote session.
pub fn telnet(p: &Painter, c: Pos2, col: Color32) {
    let r = screen(p, c + vec2(0.0, 0.5), 16.0, 12.5, col);
    p.line_segment(
        [
            pos2(r.left(), r.top() + 3.2),
            pos2(r.right(), r.top() + 3.2),
        ],
        Stroke::new(1.0_f32, col),
    );
    mini_prompt(p, pos2(r.center().x, r.center().y + 1.4), col);
}

/// Remote shell: a prompt one step further out than the local one.
pub fn rsh(p: &Painter, c: Pos2, col: Color32) {
    let st = s(col);
    for dx in [-5.6_f32, -1.2] {
        p.add(Shape::line(
            vec![
                pos2(c.x + dx, c.y - 3.6),
                pos2(c.x + dx + 3.4, c.y),
                pos2(c.x + dx, c.y + 3.6),
            ],
            st,
        ));
    }
    p.line_segment([pos2(c.x + 3.4, c.y + 4.0), pos2(c.x + 8.0, c.y + 4.0)], st);
}

/// X display manager: a monitor marked with an X.
pub fn xdmcp(p: &Painter, c: Pos2, col: Color32) {
    let scr = monitor(p, c, col);
    let st = Stroke::new(1.3_f32, col);
    let k = 2.8;
    let m = scr.center();
    p.line_segment([pos2(m.x - k, m.y - k), pos2(m.x + k, m.y + k)], st);
    p.line_segment([pos2(m.x - k, m.y + k), pos2(m.x + k, m.y - k)], st);
}

/// Remote desktop: a pointer driving someone else's screen.
pub fn rdp(p: &Painter, c: Pos2, col: Color32) {
    let scr = monitor(p, c, col);
    let o = pos2(scr.center().x - 1.6, scr.center().y - 3.2);
    p.add(Shape::convex_polygon(
        vec![
            o,
            pos2(o.x + 5.0, o.y + 3.6),
            pos2(o.x + 2.3, o.y + 3.9),
            pos2(o.x + 3.5, o.y + 6.4),
            pos2(o.x + 2.3, o.y + 6.9),
            pos2(o.x + 1.2, o.y + 4.4),
            pos2(o.x - 0.5, o.y + 6.1),
        ],
        col,
        Stroke::NONE,
    ));
}

/// Screen sharing: a monitor being watched.
pub fn vnc(p: &Painter, c: Pos2, col: Color32) {
    let scr = monitor(p, c, col);
    let m = scr.center();
    let st = Stroke::new(1.2_f32, col);
    p.add(Shape::line(arc(m, 4.6, 3.2, 0.0, std::f32::consts::PI), st));
    p.add(Shape::line(
        arc(m, 4.6, 3.2, std::f32::consts::PI, std::f32::consts::TAU),
        st,
    ));
    p.circle_filled(m, 1.3, col);
}

/// File transfer: data moving both ways.
fn transfer(p: &Painter, c: Pos2, top: f32, bottom: f32, dx: f32, head: f32, col: Color32) {
    let st = Stroke::new(if head > 2.0 { 1.3_f32 } else { 1.15_f32 }, col);
    let (lx, rx) = (c.x - dx, c.x + dx);
    p.line_segment([pos2(lx, bottom), pos2(lx, top)], st);
    p.add(Shape::line(
        vec![
            pos2(lx - head, top + head),
            pos2(lx, top),
            pos2(lx + head, top + head),
        ],
        st,
    ));
    p.line_segment([pos2(rx, top), pos2(rx, bottom)], st);
    p.add(Shape::line(
        vec![
            pos2(rx - head, bottom - head),
            pos2(rx, bottom),
            pos2(rx + head, bottom - head),
        ],
        st,
    ));
}

/// Plain file transfer.
pub fn ftp(p: &Painter, c: Pos2, col: Color32) {
    transfer(p, c, c.y - 6.4, c.y + 6.4, 3.6, 2.4, col);
}

/// File transfer inside a padlock: the same lock body as SSH.
pub fn sftp(p: &Painter, c: Pos2, col: Color32) {
    let body = Rect::from_center_size(c + vec2(0.0, 3.0), vec2(14.0, 10.4));
    p.rect_stroke(body, Rounding::same(2.2), s(col));
    p.add(Shape::line(
        arc(
            pos2(c.x, body.top() + 0.4),
            4.3,
            4.8,
            std::f32::consts::PI,
            std::f32::consts::TAU,
        ),
        s(col),
    ));
    let m = body.center();
    transfer(p, m, m.y - 2.9, m.y + 2.9, 2.5, 1.6, col);
}

/// Serial port: a pinned connector with a lead.
pub fn serial(p: &Painter, c: Pos2, col: Color32) {
    let body = Rect::from_center_size(c + vec2(0.0, -2.6), vec2(14.0, 7.4));
    p.rect_stroke(body, Rounding::same(1.8), s(col));
    for dx in [-3.8_f32, 0.0, 3.8] {
        p.circle_filled(pos2(c.x + dx, body.center().y), 1.05, col);
    }
    p.line_segment([pos2(c.x, body.bottom()), pos2(c.x, c.y + 5.8)], s(col));
    p.line_segment(
        [pos2(c.x - 4.2, c.y + 5.8), pos2(c.x + 4.2, c.y + 5.8)],
        s(col),
    );
}

/// Mobile shell: a session that survives a roaming link.
pub fn mosh(p: &Painter, c: Pos2, col: Color32) {
    let r = screen(p, c + vec2(-2.4, 3.6), 11.6, 8.8, col);
    mini_prompt(p, r.center(), col);
    let o = pos2(c.x + 2.6, c.y - 2.0);
    p.circle_filled(o, 1.0, col);
    for rad in [3.2_f32, 5.6] {
        p.add(Shape::line(
            arc(o, rad, rad, -2.36, -0.78),
            Stroke::new(1.2_f32, col),
        ));
    }
}

/// Cloud storage.
pub fn aws_s3(p: &Painter, c: Pos2, col: Color32) {
    // Three lobes whose circle intersections are the join points, so the
    // outline is one continuous path with a flat base.
    let k = 1.15_f32;
    let lobe = |cx: f32, cy: f32, r: f32, a0: f32, a1: f32| {
        arc(pos2(c.x + cx * k, c.y + cy * k), r * k, r * k, a0, a1)
    };
    let mut pts = lobe(-3.9, 1.5, 2.7, 1.571, 4.692);
    pts.extend(lobe(0.0, -0.6, 4.0, 3.292, 6.233));
    pts.extend(lobe(4.0, 1.7, 2.5, 4.710, 7.854));
    pts.push(pos2(c.x - 3.9 * k, c.y + 4.2 * k));
    p.add(Shape::line(pts, s(col)));
}
