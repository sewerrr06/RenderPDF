#let data = json(sys.inputs.at("data", default: "data.json"))
#set page(width: 100mm, height: 150mm, margin: 6mm)
#set text(font: ("Noto Sans", "Arial", "DejaVu Sans", "New Computer Modern"), lang: "uk", size: 9.5pt)
#set par(leading: 0.4em, spacing: 0.5em)
#let label(body) = text(size: 8pt, weight: "bold")[#body]
#let field(name, value) = stack(spacing: 2pt, label(name), strong(value))
#stack(
  spacing: 4mm,
  grid(columns: (1fr, auto), column-gutter: 6pt,
    stack(spacing: 2pt,
      text(size: 15pt, weight: "bold")[#data.carrier],
      label("SHIPPING LABEL / НАКЛАДНА")
    ),
    align(right)[
      #stack(spacing: 2pt, strong(data.service), data.date)
    ]
  ),
  line(length: 100%, stroke: 1.3pt),
  stack(spacing: 2pt,
    label("ВІДПРАВНИК / FROM"),
    text(weight: "bold")[#data.sender.name],
    data.sender.address
  ),
  block(width: 100%, stroke: 1.2pt, radius: 2pt, inset: 10pt,
    stack(spacing: 2pt,
      label("ОДЕРЖУВАЧ / TO"),
      text(size: 15pt, weight: "bold")[#data.recipient.name],
      data.recipient.address,
      data.recipient.phone,
    )
  ),
  grid(columns: (1fr, 1fr, 1fr), gutter: 4pt,
    field("Вага / Weight", data.weight),
    field("Місце / Parcel", data.parcel),
    field("Маршрут / Route", data.route)
  ),
  line(length: 100%, stroke: 0.8pt),
  align(center)[
    #stack(spacing: 1pt,
      text(size: 16pt, weight: "bold")[#data.tracking_number],
      if data.at("qr_text", default: "") != "" {image("qr.png", width: 42mm)},
      text(size: 8pt)[#data.instructions],
    )
  ]
)
