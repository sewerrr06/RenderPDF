# RenderPDF

Локальний сервіс для створення PDF з JSON. У панелі можна вибрати готовий шаблон, змінювати його з автоматичним переглядом, відновлювати попередні версії, створювати ключі й переглядати статистику. Для інтеграцій доступні синхронні запити, черга, пакети та підписані вебхуки.

[Специфікація](SPEC.md) · [API](docs/api.md) · [Перевірки](docs/verification.md) · [Вимірювання](docs/performance.md) · [Розгортання](docs/deployment.md) · [Огляд архітектури](docs/architecture-review.md) · [Пріоритети розвитку](docs/roadmap.md)

## Запуск

Потрібні Docker з Compose, POSIX shell та OpenSSL. Go на хості для запуску не потрібен.

```sh
./scripts/setup.sh
docker compose up --build -d --wait
curl -fsS http://127.0.0.1:18080/healthz
```

Відкрийте [панель RenderPDF](http://127.0.0.1:18080). Для першого входу використайте значення `ADMIN_PASSWORD` з локального файлу `.env`. Повторний запуск скрипта зберігає чинні секрети. На macOS можна скопіювати пароль без виведення в термінал.

```sh
sed -n 's/^ADMIN_PASSWORD=//p' .env | tr -d '\n' | pbcopy
```

У розділі **API keys** натисніть **Create key**. Збережіть повний ключ одразу. Для цього прикладу передайте його у змінній середовища `RENDERPDF_API_KEY`.

```sh
curl --fail-with-body -sS http://127.0.0.1:18080/v1/render/typst \
  -H "X-API-Key: $RENDERPDF_API_KEY" -H 'Content-Type: application/json' \
  -d '{"content":"#let d = json(sys.inputs.data)\n= #d.title","data":{"title":"Привіт, світе!"}}' \
  -o hello.pdf
```

Для відтворення прикладу рахунку з готовими даними можна скористатися `jq`.

```sh
jq '{data: .}' starters/templates/invoice.json | \
  curl --fail-with-body -sS http://127.0.0.1:18080/v1/templates/invoice/render \
  -H "X-API-Key: $RENDERPDF_API_KEY" -H 'Content-Type: application/json' \
  --data-binary @- -o invoice.pdf
```

`docker compose down` зупиняє локальний стек зі збереженням іменованих томів. Зберігайте `.env` разом із резервними копіями в захищеному місці. Зміна ключа шифрування зробить старі повідомлення черги недоступними.

## Приклади

| Шаблон | Дані | PDF |
|---|---|---|
| Рахунок із ПДВ і QR | [invoice.json](starters/templates/invoice.json) | [Рахунок](output/pdf/invoice.pdf) |
| Акт виконаних робіт | [act-of-completion.json](starters/templates/act-of-completion.json) | [Акт](output/pdf/act-of-completion.pdf) |
| Сертифікат | [certificate.json](starters/templates/certificate.json) | [Сертифікат](output/pdf/certificate.pdf) |
| Звіт | [analytical-report.json](starters/templates/analytical-report.json) | [Звіт](output/pdf/analytical-report.pdf) |
| Етикетка 100 × 150 мм | [shipping-label.json](starters/templates/shipping-label.json) | [Етикетка](output/pdf/shipping-label.pdf) |

Дані, реквізити й QR демонстраційні. Перевірте податкові правила, округлення та формат платежу перед комерційним використанням.

## Як працює сервіс

- Go 1.26, Gin, pgx/v5, PostgreSQL 16, SQLC і Goose. API запускає міграції під advisory lock і додає приклади один раз під час створення робочого простору. Старі версії зберігаються до видалення шаблону.
- Redis 7 обслуговує кеш ключів, ковзне вікно запитів, бронювання квоти та Streams. PostgreSQL фіксує лічильник і метадані завдань в одній транзакції. Лічильник у Redis звіряється щохвилини. Вхідні дані рендерингу відсутні в таблиці завдань.
- Typst 0.14.2 працює в окремому процесі на кожний документ. Linux launcher обмежує віртуальну пам’ять, розмір вихідного файла та мережеві системні виклики. Робочий каталог у tmpfs видаляється після рендерингу. Шрифти Inter, Roboto й Noto Sans включено в образ.
- Для HTML використано Go html/template та Gotenberg на внутрішній мережі Docker. PostgreSQL, Redis, worker і Gotenberg не публікують порти на хості.
- Бінарні відповіді не потрапляють у сховище. Для URL і асинхронних завдань використовується приватний бакет MinIO. Підписання обмежене першими 24 годинами від завершення. Фонове видалення провайдером за lifecycle може відбутися пізніше.
- Порт API за замовчуванням 18080, MinIO 19000, обидва прив’язані до loopback. Налаштування `API_PORT`, `S3_PORT`, `CONCURRENCY` (6), `RATE_LIMIT` (600 запитів за хвилину), `MONTHLY_LIMIT` (10 000 документів для першого простору під час створення) можна задати у `.env`.

## Перевірки

```sh
./scripts/test.sh
python3 scripts/smoke.py
python3 scripts/isolation.py
python3 scripts/benchmark.py -c 6 -n 50
python3 scripts/benchmark.py -c 200 -n 200
terraform -chdir=infra init -backend=false
terraform -chdir=infra validate
```

Для першої команди потрібні Go 1.26, C-компілятор для race detector і Docker. Тести реального рендерингу на хості використовують Typst у PATH, на Linux також потрібен typst-sandbox. Poppler додає перевірку вмісту та кількості сторінок. За відсутності цих утиліт частина тестів пропускається. Для відтворення SQLC-коду виконайте `sqlc generate` версією 1.31.1.

Python-скрипти користуються стандартною бібліотекою й локальним стеком. Вони створюють та відкликають тестові ключі. Smoke і benchmark витрачають квоту власника. Isolation створює і видаляє окремий тестовий простір. Тестові об’єкти підпадають під lifecycle. Benchmark потребує Go і повертає ненульовий код за p95 ≥ 100 мс або за наявності помилок. Команди перевірки свідомо не запускають Terraform apply.

## Межі поточної версії

Це локальний MVP. Під навантаженням у 200 одночасних запитів цільової затримки не досягнуто. Оплата, персональні ролі користувачів, SSO, автоматичне масштабування та відновлення з резервних копій залишаються окремими задачами. Перевірки MinIO не підтверджують поведінку реального R2 або AWS S3. Для недовірених зовнішніх клієнтів потрібна додаткова ізоляція процесів і аудит перед публікацією.
