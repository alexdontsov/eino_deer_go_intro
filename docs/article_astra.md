# Как устроен Deep Research на Go: граф агентов, MCP и Human-in-the-Loop в Eino

Написать на Go приложение, которое отправляет запрос языковой модели и получает текстовый ответ, несложно. Задача становится интереснее, когда одного запроса недостаточно. Представим, что нам необходимо исследовать несколько технологий, изучить их документацию, сравнить эксплуатационные характеристики и подготовить рекомендации по выбору архитектуры.

При этом мы хотим, чтобы приложение сначала составило план исследования и показало его пользователю. Пользователь сможет изменить план, после чего система выполнит поиск, обработает результаты и подготовит отчёт. Если информации окажется недостаточно, потребуется дополнительное исследование.

А теперь добавим ещё одно требование: между получением плана и его подтверждением пользователь может закрыть браузер, а сервер — перезапуститься. После этого исследование должно продолжиться с сохранённой точки.

Как организовать такой процесс? Где хранить промежуточные результаты? Как передавать управление между агентами? Как приостановить выполнение приложения, не удерживая открытым HTTP-запрос?

Чтобы разобраться с этими вопросами, я подготовил учебное приложение на Go, взяв за основу архитектуру Deer-Go и фреймворк [Eino](https://github.com/cloudwego/eino) от CloudWeGo.

В качестве сквозного примера будем использовать следующий запрос:

> Подбери стек мониторинга и наблюдаемости для Go-бэкенда. Сравни Prometheus, VictoriaMetrics и другие решения, оцени интеграцию с OpenTelemetry, особенности развёртывания и стоимость эксплуатации. Предложи несколько вариантов архитектуры для небольшого и высоконагруженного проекта.

На этом примере разберём устройство графа агентов, механизм маршрутизации, хранение состояния, подтверждение плана пользователем и подключение внешних инструментов. Исходный код учебного приложения доступен в репозитории:

**[github.com/alexdontsov/eino_deer_go_intro](https://github.com/alexdontsov/eino_deer_go_intro)**

В проекте реализованы HTTP API, потоковая передача событий через SSE, сохранение контрольных точек в SQLite и подключение MCP-инструментов для поиска информации и выполнения Python-кода.

В качестве языковой модели используется локальная `qwen2.5:3b`, запущенная через Ollama. Размер загружаемой модели — около 2 ГБ.

Основная цель статьи — разобраться не столько в возможностях конкретной языковой модели, сколько в организации всего процесса исследования на Go.

## 1. Что такое Deep Research

Если попросить языковую модель сравнить Prometheus и VictoriaMetrics, она, скорее всего, сможет перечислить основные различия этих систем на основании знаний, полученных во время обучения.

Однако для принятия архитектурного решения этого недостаточно. Необходимо учитывать актуальные возможности продуктов, требования к ресурсам, способы масштабирования, поддержку OpenTelemetry и особенности хранения данных.

Такую задачу удобнее разбить на несколько этапов:

1. Определить вопросы, на которые необходимо ответить.
2. Составить план исследования.
3. Собрать информацию по каждому пункту.
4. Оценить, достаточно ли полученных данных.
5. При необходимости дополнить исследование.
6. Подготовить итоговый отчёт.

Подобный подход принято называть **Deep Research**.

При этом Deep Research не определяет конкретную архитектуру приложения. Исследовательский цикл можно реализовать одним агентом с набором инструментов или распределить обязанности между несколькими специализированными агентами.

В Deer-Go используется второй вариант.

### Зачем несколько агентов, если языковая модель одна

Под агентом в данном случае не обязательно подразумевается отдельный сервис или отдельная языковая модель.

Несколько агентов могут использовать один экземпляр LLM, но отличаться:

- системными промптами;
- доступными инструментами;
- входным контекстом;
- форматом результата;
- правилами перехода к следующему этапу.

Например, агенту, составляющему план исследования, необязательно предоставлять доступ к выполнению Python-кода. А агенту, который формирует итоговый отчёт, не требуется самостоятельно управлять подтверждением плана пользователем.

Разделение обязанностей позволяет независимо изменять промпты и логику отдельных компонентов. Хотя у такого подхода есть и обратная сторона: увеличивается количество обращений к модели, а вместе с ним — время выполнения исследования.

## 2. Архитектура Deer-Go

Deer-Go представляет собой реализацию исследовательского процесса на Go, основанную на подходе [DeerFlow](https://github.com/bytedance/deer-flow).

Для организации взаимодействия компонентов используется Eino — фреймворк для разработки LLM-приложений на Go. Среди прочего он предоставляет API для построения графов выполнения, работы с языковыми моделями, инструментами, общим состоянием и контрольными точками.

В рассматриваемом приложении можно выделить следующие компоненты.

| Компонент | Назначение |
|---|---|
| **Coordinator** | Обрабатывает исходный запрос и выбирает начальный маршрут выполнения |
| **Background Investigator** | Выполняет предварительное исследование, если соответствующий режим включён |
| **Planner** | Составляет или корректирует план исследования |
| **Human** | Обрабатывает подтверждение плана и запросы пользователя на его изменение |
| **Research Team** | Выполняет отдельные задачи из плана с помощью доступных инструментов |
| **Reporter** | Формирует итоговый отчёт на основании собранных материалов |

В упрощённом виде граф выглядит следующим образом:

```text
                     START
                       │
                       ▼
                  Coordinator ──────────────► END
                       │
                       ├──► Background Investigator
                       │              │
                       ▼              │
            ┌──────► Planner ◄────────┘
            │          │
            │          ▼
            │        Human
            │          │
            ├──────────┤ Изменить план
            │          │
            │          │ Подтвердить
            │          ▼
            │    Research Team
            │          │
            └──────────┤ Дополнить исследование
                       │
                       ▼
                    Reporter
                       │
                       ▼
                      END
```

```mermaid
flowchart TD
    START([START]) --> Coordinator
    Coordinator -->|handoff_to_planner| Planner
    Coordinator -->|EnableBackgroundInvestigation| BI[Background Investigator]
    Coordinator -->|small talk| END1([END])
    BI --> Planner
    Planner -->|HasEnoughContext| Reporter
    Planner -->|план готов| Human
    Human -->|edit_plan| Planner
    Human -->|accepted| RT[Research Team]
    RT -->|незаполненный research-шаг| Researcher
    RT -->|незаполненный processing-шаг| Coder
    Researcher --> RT
    Coder --> RT
    RT -->|шаги готовы, лимит итераций| Reporter
    RT -->|нужно допланировать| Planner
    Reporter --> END2([END])
```

Для нашего запроса Coordinator передаёт управление Planner. Тот формирует список задач: сравнить системы хранения метрик, изучить интеграцию с OpenTelemetry, оценить требования к ресурсам и подготовить варианты архитектуры.

Если автоматическое подтверждение отключено, граф останавливается в узле Human. После согласования плана Research Team приступает к выполнению отдельных задач.

Полученные результаты сохраняются в общем состоянии. Если требуется дополнительное исследование, граф может вернуться к Planner с уже собранными материалами.

### Почему граф, а не обычный `for` и `switch`

На Go подобную систему вполне можно реализовать без специализированного фреймворка.

Например, создать структуру состояния и выполнять обработчики в цикле:

```go
for state.Goto != End {
    switch state.Goto {
    case Coordinator:
        runCoordinator(state)

    case Planner:
        runPlanner(state)

    case Human:
        runHuman(state)

    case ResearchTeam:
        runResearchTeam(state)

    case Reporter:
        runReporter(state)
    }
}
```

Для небольшого приложения такой вариант может оказаться даже предпочтительнее.

Проблемы начинаются, когда отдельные обработчики сами превращаются в многошаговые процессы. Например, исследовательский агент должен обратиться к модели, получить запрос на использование инструмента, выполнить его и повторно передать результат модели.

Кроме того, необходимо самостоятельно реализовать:

- сохранение и восстановление выполнения;
- обработку прерываний;
- ограничение числа итераций;
- наблюдение за выполнением отдельных компонентов;
- композицию вложенных процессов.

В Eino значительная часть этой инфраструктуры уже реализована. Основной граф можно собрать из отдельных подграфов, каждый из которых имеет собственные узлы и правила выполнения.

За это приходится платить дополнительным уровнем абстракции. Чтобы понять, почему граф перешёл в определённый узел, иногда недостаточно посмотреть на возвращаемое значение функции — необходимо также учитывать текущее состояние графа и зарегистрированные ветвления.

Ниже разберём этот механизм подробнее.

## 3. Как устроен отдельный агент

Прежде чем переходить к основному графу приложения, рассмотрим устройство одного агента.

В Deer-Go используется структура, состоящая из трёх основных этапов:

```text
┌────────────────────────────┐
│            Load            │
│    Подготовка контекста    │
└──────────────┬─────────────┘
               │
               ▼
┌────────────────────────────┐
│             LLM            │
│     Обращение к модели     │
└──────────────┬─────────────┘
               │
               ▼
┌────────────────────────────┐
│           Router           │
│    Обработка результата    │
│    и выбор следующего узла │
└────────────────────────────┘
```

```mermaid
flowchart LR
    Load[Load: контекст и промпт] --> LLM[LLM]
    LLM --> Router[Router: State.Goto]
```

### Load: подготовка контекста

Задача Load — подготовить данные, необходимые модели для выполнения конкретной работы.

Например, при первом запуске Planner получает исходный запрос пользователя и инструкции по формированию плана.

При повторном планировании контекст может содержать дополнительные данные:

- ранее сформированный план;
- результаты выполненных шагов;
- замечания пользователя;
- ограничения исследования.

У исследовательского агента контекст будет другим. Вместо всего исходного запроса ему может потребоваться конкретная задача:

> Изучи способы интеграции OpenTelemetry Collector с Prometheus и VictoriaMetrics. Сравни доступные механизмы передачи метрик и требования к конфигурации.

Подготовку контекста имеет смысл отделять от обращения к модели. Тогда изменение формата сообщений или добавление новых данных не требует изменения механизма выполнения LLM.

### LLM: обращение к языковой модели

Результат обращения к модели зависит от назначения агента.

Planner должен сформировать структурированный план, исследовательский агент — обработать информацию или запросить вызов инструмента, а Reporter — подготовить связный текст отчёта.

При этом ответ модели не обязательно содержит текст, предназначенный для пользователя. Он может содержать `ToolCalls` — запросы на выполнение внешних действий.

Само приложение определяет, какие действия доступны модели и каким образом они будут выполнены.

### Router: обработка результата

Router получает результат предыдущего этапа, изменяет состояние исследования и определяет дальнейший маршрут.

Например, после формирования плана необходимо сохранить его в `State` и направить выполнение в Human. После получения решения пользователя потребуется либо начать исследование, либо вернуть план на доработку.

Логика конкретного перехода находится внутри соответствующего агента. Основному графу остаётся получить имя следующего узла и выполнить переход.

## 4. Общее состояние и маршрутизация в Eino

### Что хранится в State

Во время исследования приложению необходимо сохранять не только историю сообщений, но и структурированные данные: план, результаты выполнения отдельных задач, настройки и решение пользователя.

Для этого используется общее состояние графа — `State`.

Объявление из `biz/model/state.go`:

```go
type State struct {
    Messages []*schema.Message `json:"messages,omitempty"`

    Goto                           string `json:"goto,omitempty"`
    CurrentPlan                    *Plan  `json:"current_plan,omitempty"`
    Locale                         string `json:"locale,omitempty"`
    PlanIterations                 int    `json:"plan_iterations,omitempty"`
    BackgroundInvestigationResults string `json:"background_investigation_results"`
    InterruptFeedback              string `json:"interrupt_feedback,omitempty"`

    MaxPlanIterations             int  `json:"max_plan_iterations,omitempty"`
    MaxStepNum                    int  `json:"max_step_num,omitempty"`
    AutoAcceptedPlan              bool `json:"auto_accepted_plan"`
    EnableBackgroundInvestigation bool `json:"enable_background_investigation"`
}
```

Поле плана в состоянии называется `CurrentPlan`, а не `Plan`. Маршрут хранится в `Goto`, решение пользователя — в `InterruptFeedback`.

Важная деталь: `State` содержит как данные исследования, так и информацию, необходимую для маршрутизации.

Например, результат выполнения исследовательского шага хранится внутри плана, а имя следующего узла — в `State.Goto`.

Использование общего состояния избавляет от необходимости передавать весь план и историю исследования через аргументы каждой функции. Однако появляется неявная зависимость между компонентами: необходимо понимать, какой узел изменяет конкретное поле и в какой момент.

### Регистрация подграфов

Основной граф собирается в `biz/eino/builder.go`. Сначала создаётся граф с фабрикой состояния, затем каждый агент регистрируется как узел-подграф:

```go
g := compose.NewGraph[I, O](
    compose.WithGenLocalState(genFunc),
)

coordinatorGraph := NewCAgent[I, O](ctx)
plannerGraph := NewPlanner[I, O](ctx)
reporterGraph := NewReporter[I, O](ctx)
researchTeamGraph := NewResearchTeamNode[I, O](ctx)
researcherGraph := NewResearcher[I, O](ctx)
bIGraph := NewBAgent[I, O](ctx)
coder := NewCoder[I, O](ctx)
human := NewHumanNode[I, O](ctx)

_ = g.AddGraphNode(consts.Coordinator, coordinatorGraph, compose.WithNodeName(consts.Coordinator))
_ = g.AddGraphNode(consts.Planner, plannerGraph, compose.WithNodeName(consts.Planner))
_ = g.AddGraphNode(consts.Reporter, reporterGraph, compose.WithNodeName(consts.Reporter))
_ = g.AddGraphNode(consts.ResearchTeam, researchTeamGraph, compose.WithNodeName(consts.ResearchTeam))
_ = g.AddGraphNode(consts.Researcher, researcherGraph, compose.WithNodeName(consts.Researcher))
_ = g.AddGraphNode(consts.Coder, coder, compose.WithNodeName(consts.Coder))
_ = g.AddGraphNode(consts.BackgroundInvestigator, bIGraph, compose.WithNodeName(consts.BackgroundInvestigator))
_ = g.AddGraphNode(consts.Human, human, compose.WithNodeName(consts.Human))
```

Фабрика `genFunc` создаётся в HTTP-обработчике: туда попадают `Messages`, лимиты и флаги из запроса. После регистрации узлов задаются ветвления, ребро `START → Coordinator` и компиляция с `CheckPointStore`.

В исходном коде ошибки `AddGraphNode` присваиваются `_`. Здесь `g` — основной граф приложения, а `plannerGraph` — предварительно собранный подграф агента.

Для основного графа Planner выглядит как обычный узел. Количество внутренних этапов, используемые промпты и способ обращения к модели остаются деталями реализации подграфа.

Аналогичным образом регистрируются остальные компоненты.

### Как Eino выбирает следующий узел

Для организации условных переходов используется `GraphBranch`.

```go
if err := g.AddBranch(
    consts.Coordinator,
    compose.NewGraphBranch(agentHandOff, outMap),
); err != nil {
    return fmt.Errorf("add coordinator branch: %w", err)
}

if err := g.AddBranch(
    consts.Planner,
    compose.NewGraphBranch(agentHandOff, outMap),
); err != nil {
    return fmt.Errorf("add planner branch: %w", err)
}
```

При создании ветвления передаются две основные составляющие:

- `agentHandOff` — функция, возвращающая имя следующего узла;
- `outMap` — набор допустимых направлений перехода.

Набор направлений необходим, чтобы возможные связи между узлами были известны графу до начала выполнения.

В Deer-Go для разных агентов используется общая функция передачи управления.

Фактическая реализация из `biz/eino/builder.go` короче: ошибка `ProcessState` игнорируется, пустой маршрут не проверяется.

```go
func agentHandOff(ctx context.Context, input string) (next string, err error) {
    defer func() {
        ilog.EventInfo(ctx, "agent_hand_off", "input", input, "next", next)
    }()
    _ = compose.ProcessState[*model.State](ctx, func(_ context.Context, state *model.State) error {
        next = state.Goto
        return nil
    })
    return next, nil
}
```

Обратите внимание, что `agentHandOff` не анализирует результат языковой модели. Входная строка используется только в логе.

В production разумнее вернуть ошибку `ProcessState` и не продолжать выполнение с пустым `next`. В учебном коде это не сделано.

Решение о следующем переходе уже принято внутри Router и сохранено в `State.Goto`.

В результате маршрутизация состоит из трёх операций:

```text
Router
  │
  │ state.Goto = consts.Planner
  ▼
agentHandOff
  │
  │ return state.Goto
  ▼
GraphBranch
  │
  ▼
Planner
```

```mermaid
sequenceDiagram
    participant Router
    participant State
    participant HandOff as agentHandOff
    participant Branch as GraphBranch
    participant Next as Planner
    Router->>State: Goto = planner
    Router-->>HandOff: output
    HandOff->>State: читать Goto
    HandOff-->>Branch: "planner"
    Branch->>Next: выполнить узел
```

У такого подхода есть интересная особенность: имя следующего узла может одновременно присутствовать в выходном значении Router и в общем состоянии.

Если результат Router уже содержит маршрут, можно было бы использовать непосредственно его. Хранение маршрута в `State` — архитектурное решение Deer-Go, а не обязательное требование Eino.

При изменении такой реализации важно определить единственный источник истины и не допускать расхождения между возвращаемым значением и `State.Goto`.

### Как работает compose.ProcessState

Для доступа к состоянию графа используется `compose.ProcessState`.

Например, чтобы изменить маршрут:

```go
err := compose.ProcessState[*model.State](
    ctx,
    func(_ context.Context, state *model.State) error {
        state.Goto = consts.Planner
        return nil
    },
)
if err != nil {
    return fmt.Errorf("update graph state: %w", err)
}
```

Функция получает состояние текущего графа и передаёт его обработчику.

Внутри обработчика можно прочитать план, сохранить результат исследования, изменить маршрут или обработать решение пользователя.

При этом наличие общего состояния не отменяет необходимости проектировать правила его изменения. Особенно это важно, если в дальнейшем предполагается параллельное выполнение исследовательских задач.

### Как Coordinator определяет маршрут

Фактический Router из `biz/eino/coordinator.go` учитывает не любой `ToolCall`, а инструмент передачи управления, и добавляет запасной путь для небольших локальных моделей, которые отвечают текстом вместо tool calling:

```go
func router(ctx context.Context, input *schema.Message, opts ...any) (output string, err error) {
    err = compose.ProcessState[*bizmodel.State](ctx, func(_ context.Context, state *bizmodel.State) error {
        defer func() {
            output = state.Goto
        }()
        state.Goto = compose.END
        if input != nil && len(input.ToolCalls) > 0 && isHandoffTool(input.ToolCalls[0].Function.Name) {
            argMap := map[string]string{}
            _ = json.Unmarshal([]byte(input.ToolCalls[0].Function.Arguments), &argMap)
            handoffFromCoordinator(state, argMap["locale"])
            return nil
        }

        userText := lastUserText(state.Messages)
        if !isLikelySmallTalk(userText) {
            ilog.EventInfo(ctx, "coordinator_fallback_handoff", "user", userText)
            handoffFromCoordinator(state, "")
        }
        return nil
    })
    return output, nil
}
```

`handoffFromCoordinator` выставляет `Goto` в Planner либо в Background Investigator, если включён `EnableBackgroundInvestigation`.

В этом Router предусмотрены такие маршруты:

| Условие | Следующий узел |
|---|---|
| Модель не вернула handoff-tool, запрос похож на small talk | `compose.END` |
| Есть `handoff_to_planner` (или fallback), предварительное исследование отключено | Planner |
| Есть `handoff_to_planner` (или fallback), предварительное исследование включено | Background Investigator |

Для нашего запроса ожидается переход к исследованию. Если же пользователь задаст простой вопрос, не требующий дополнительных действий, Coordinator может завершить выполнение графа.

Здесь необходимо учитывать контракт между системным промптом Coordinator, доступными ему инструментами и Router.

Само по себе наличие `ToolCalls` не означает, что модель запросила именно исследование. Поэтому в коде проверяется имя инструмента через `isHandoffTool`.

Если расширять набор инструментов Coordinator, этой проверки и fallback для small talk может оказаться недостаточно.

## 5. Как Planner формирует план исследования

Обычный текстовый список задач удобен для человека, но неудобен для программы, которой предстоит выполнять эти задачи и отслеживать их состояние.

Поэтому результат работы Planner представляется в виде структуры `Plan`.

```go
type Plan struct {
    Locale           string `json:"locale"`
    HasEnoughContext bool   `json:"has_enough_context"`
    Thought          string `json:"thought"`
    Title            string `json:"title"`
    Steps            []Step `json:"steps"`
}

type Step struct {
    NeedWebSearch bool     `json:"need_web_search"`
    Title         string   `json:"title"`
    Description   string   `json:"description"`
    StepType      StepType `json:"step_type"`
    ExecutionRes  *string  `json:"execution_res,omitempty"`
}
```

Каждый шаг содержит описание задачи, тип работы, признак необходимости веб-поиска и результат выполнения.

Router Planner (`biz/eino/planner.go`) разбирает JSON из ответа модели и выбирает следующий узел:

```go
func routerPlanner(ctx context.Context, input *schema.Message, opts ...any) (output string, err error) {
    err = compose.ProcessState[*model.State](ctx, func(_ context.Context, state *model.State) error {
        defer func() {
            output = state.Goto
        }()
        state.Goto = compose.END
        state.CurrentPlan = &model.Plan{}
        payload := extractJSONContent(input.Content)
        err = json.Unmarshal([]byte(payload), state.CurrentPlan)
        if err != nil {
            if state.PlanIterations > 0 {
                state.Goto = consts.Reporter
                return nil
            }
            return nil
        }
        state.PlanIterations++
        if state.MaxStepNum > 0 && len(state.CurrentPlan.Steps) > state.MaxStepNum {
            state.CurrentPlan.Steps = state.CurrentPlan.Steps[:state.MaxStepNum]
        }
        if state.CurrentPlan.HasEnoughContext {
            state.Goto = consts.Reporter
            return nil
        }
        state.Goto = consts.Human
        return nil
    })
    return output, nil
}
```

Условия перехода:

| Условие | Следующий узел |
|---|---|
| JSON плана не разобрался и это первая попытка | `compose.END` |
| JSON плана не разобрался, но итерации уже были | Reporter |
| `HasEnoughContext == true` | Reporter |
| план принят, контекста недостаточно | Human (`human_feedback`) |

`extractJSONContent` снимает markdown-ограждение \`\`\`json, которое часто добавляют локальные модели. Лимит `MaxStepNum` обрезает хвост плана, даже если модель проигнорировала ограничение.

Для нашего запроса план может выглядеть следующим образом. Ниже приведён иллюстративный пример содержимого; фактический JSON из прогона приведён в разделе «Что получилось на практике».

**План исследования: выбор стека наблюдаемости для Go-бэкенда**

| № | Задача | Тип работы | Веб-поиск |
|---|---|---|---|
| 1 | Сравнить архитектуру Prometheus и VictoriaMetrics | Исследование | Да |
| 2 | Изучить интеграцию с OpenTelemetry | Исследование | Да |
| 3 | Сравнить хранение метрик и механизмы масштабирования | Исследование | Да |
| 4 | Оценить эксплуатационные затраты | Анализ | По необходимости |
| 5 | Подготовить варианты архитектуры | Анализ | Нет |

Такое представление позволяет работать с каждой задачей независимо от остальных.

### Почему ExecutionRes имеет тип *string

Рассмотрим поле:

```go
ExecutionRes *string `json:"execution_res,omitempty"`
```

Использование указателя позволяет отличить отсутствие результата от сохранённой строки.

```go
step.ExecutionRes == nil
```

В этом случае результат ещё не записан.

После выполнения шага можно сохранить его следующим образом:

```go
result := "Результат исследования"

step.ExecutionRes = &result
```

Но здесь есть нюанс: ненулевой указатель может указывать на пустую строку.

```go
result := ""

step.ExecutionRes = &result
```

Если пустой результат не считается успешным выполнением, одной проверки на `nil` недостаточно.

Например:

```go
func hasResult(step Step) bool {
    return step.ExecutionRes != nil &&
        strings.TrimSpace(*step.ExecutionRes) != ""
}
```

Для учебной реализации такого признака может быть достаточно. В более сложной системе я бы разделил состояние выполнения задачи и её результат.

Например, ввёл отдельные статусы:

```go
type StepStatus string

const (
    StepPending StepStatus = "pending"
    StepRunning StepStatus = "running"
    StepDone    StepStatus = "done"
    StepFailed  StepStatus = "failed"
)
```

Тогда можно отличить ещё не запущенный шаг от шага, который завершился ошибкой, но уже успел обратиться к внешним инструментам.

### Что делать, если модель вернула некорректный план

Структура Go сама по себе не гарантирует, что языковая модель вернёт корректные данные.

Даже если ответ удалось десериализовать, план может содержать пустые задачи, неизвестные типы шагов или не соответствовать исходному запросу.

Поэтому между получением ответа модели и передачей плана следующему агенту полезно добавить валидацию.

Минимальный вариант:

```go
func validatePlan(plan *Plan) error {
    if plan == nil {
        return errors.New("plan is nil")
    }

    if strings.TrimSpace(plan.Title) == "" {
        return errors.New("empty plan title")
    }

    if !plan.HasEnoughContext && len(plan.Steps) == 0 {
        return errors.New("empty research plan")
    }

    for i, step := range plan.Steps {
        if strings.TrimSpace(step.Title) == "" {
            return fmt.Errorf("step %d: empty title", i)
        }

        if strings.TrimSpace(step.Description) == "" {
            return fmt.Errorf("step %d: empty description", i)
        }
    }

    return nil
}
```

Это пример дополнительной проверки, которую можно использовать при развитии проекта.

Для небольших локальных моделей особенно полезно ограничивать количество попыток повторной генерации структурированного ответа. Иначе ошибка формирования плана может превратиться в бесконечный цикл обращений к LLM.

## 6. Human-in-the-Loop: как остановить граф и дождаться пользователя

Предположим, Planner сформировал план исследования, но пользователь хочет добавить ещё одно требование: сравнить не только системы хранения метрик, но и варианты сбора логов и трассировок.

Можно было бы запустить исследование заново с изменённым запросом. Однако в этом случае мы потеряем уже сформированный план и контекст предыдущего взаимодействия.

Вместо этого Deer-Go использует Human-in-the-Loop — механизм, позволяющий пользователю вмешаться в выполнение графа.

### Обработка решения пользователя

После Planner управление переходит в Human.

Логику его Router можно представить следующим образом:

```go
func routerHuman(
    ctx context.Context,
    input string,
    opts ...any,
) (string, error) {
    var output string

    err := compose.ProcessState[*model.State](
        ctx,
        func(_ context.Context, state *model.State) error {
            defer func() {
                state.InterruptFeedback = ""
            }()

            if state.AutoAcceptedPlan {
                state.Goto = consts.ResearchTeam
            } else {
                switch state.InterruptFeedback {
                case consts.AcceptPlan:
                    state.Goto = consts.ResearchTeam

                case consts.EditPlan:
                    state.Goto = consts.Planner

                default:
                    return compose.InterruptAndRerun
                }
            }

            output = state.Goto
            return nil
        },
    )

    return output, err
}
```

Поведение этого узла определяется следующими условиями:

| Условие | Действие |
|---|---|
| Автоматическое подтверждение включено | Перейти в Research Team |
| Получен `AcceptPlan` | Перейти в Research Team |
| Получен `EditPlan` | Вернуться к Planner |
| Решение пользователя отсутствует | Приостановить граф |

После обработки `InterruptFeedback` очищается. Если этого не сделать, решение, принятое для предыдущей версии плана, может повторно повлиять на следующий запуск узла.

Также важно разделять команду `EditPlan` и содержание пользовательских исправлений.

Команда определяет маршрут, но Planner дополнительно должен получить сам комментарий пользователя. Например:

> Добавь сравнение Loki и альтернативных систем хранения логов. Учти возможность централизованного сбора трассировок через OpenTelemetry Collector.

Этот текст необходимо передать планировщику вместе с предыдущей версией плана.

### Что делает InterruptAndRerun

Обратите внимание на следующую строку:

```go
return compose.InterruptAndRerun
```

`InterruptAndRerun` — специальный управляющий сигнал Eino. Он сообщает механизму выполнения графа, что дальнейшую работу необходимо приостановить.

После восстановления прерванный узел запускается повторно.

Благодаря этому внутри Router не нужен цикл ожидания ответа пользователя.

Не приходится создавать канал, удерживать горутину или периодически проверять состояние в базе данных. Приложение может завершить текущий HTTP-запрос и продолжить выполнение после получения следующего.

Последовательность взаимодействия выглядит так:

```text
Клиент         HTTP API        Eino Graph        SQLite
   │               │                │               │
   │ Запрос        │                │               │
   ├──────────────►│                │               │
   │               │ Invoke         │               │
   │               ├───────────────►│               │
   │               │                │ Planner       │
   │               │                │ Human         │
   │               │                │               │
   │               │                │ Checkpoint    │
   │               │                ├──────────────►│
   │               │ Interrupt      │               │
   │               │◄───────────────┤               │
   │ План          │                │               │
   │◄──────────────┤                │               │
   │               │                │               │
   │ AcceptPlan    │                │               │
   ├──────────────►│                │               │
   │               │ Resume         │               │
   │               ├───────────────►│               │
   │               │                │ Get           │
   │               │                ├──────────────►│
   │               │                │◄──────────────┤
   │               │                │ Human         │
   │               │                │ Research Team │
   │               │                │               │
```

```mermaid
sequenceDiagram
    participant Client
    participant API as POST /api/chat/stream
    participant Graph as Eino Graph
    participant SQLite
    Client->>API: запрос, auto_accepted_plan=false
    API->>Graph: Stream + CheckPointID
    Graph->>Graph: Planner
    Graph->>SQLite: Set(thread_id)
    Graph-->>API: InterruptAndRerun
    API-->>Client: event interrupt
    Client->>API: тот же thread_id, interrupt_feedback=accepted
    API->>Graph: Stream + StateModifier
    Graph->>SQLite: Get(thread_id)
    Graph->>Graph: Human → Research Team
```

При повторном запуске Human получает решение пользователя и выбирает следующий маршрут.

### Как отличить прерывание от ошибки

В Go сигнал прерывания передаётся через механизм ошибок. Поэтому приложение должно отличать ожидаемую остановку графа от ошибки выполнения.

Для этого используется `compose.ExtractInterruptInfo`.

```go
result, err := runner.Invoke(ctx, input)

if info, ok := compose.ExtractInterruptInfo(err); ok {
    // Передаём клиенту информацию
    // о необходимости подтверждения.
    handleInterrupt(info)
    return
}

if err != nil {
    // Ошибка модели, инструмента
    // или выполнения графа.
    handleError(err)
    return
}

handleResult(result)
```

Здесь `handleInterrupt`, `handleError` и `handleResult` обозначают прикладные обработчики.

В учебном HTTP-обработчике (`biz/handler/deer.go`) это выглядит так: граф запускается через `Stream` с `CheckPointID = thread_id`, а при resume решение пользователя записывается в `State` через `WithStateModifier`:

```go
_, err = r.Stream(ctx, consts.Coordinator,
    compose.WithCheckPointID(req.ThreadID),
    compose.WithStateModifier(func(ctx context.Context, path compose.NodePath, state any) error {
        s := state.(*model.State)
        s.InterruptFeedback = req.InterruptFeedback
        if req.InterruptFeedback == "edit_plan" {
            s.Messages = append(s.Messages, req.Messages...)
        }
        return nil
    }),
    compose.WithCallbacks(&infra.LoggerCallback{
        ID:  req.ThreadID,
        SSE: w,
    }),
)

if info, ok := compose.ExtractInterruptInfo(err); ok {
    data := &model.ChatResp{
        ThreadID:     req.ThreadID,
        FinishReason: "interrupt",
        Options: []map[string]any{
            {"text": "редактировать план", "value": "edit_plan"},
            {"text": "начать выполнение", "value": "accepted"},
        },
    }
    dB, _ := json.Marshal(data)
    w.WriteEvent("", "interrupt", dB)
}
```

Поле запроса — `interrupt_feedback` со значениями `accepted` и `edit_plan`. Отдельного `/confirm` нет: подтверждение — повторный `POST /api/chat/stream` с тем же `thread_id`.

Само прерывание не решает вопрос сохранения состояния между HTTP-запросами. Для этого потребуется механизм контрольных точек.

## 7. CheckPointStore: как продолжить исследование после перезапуска

Остановить выполнение графа недостаточно. При следующем запросе необходимо восстановить план, промежуточные результаты и информацию о том, на каком этапе остановилась обработка.

В Eino для этого предусмотрен `CheckPointStore`.

### Интерфейс хранилища

```go
type CheckPointStore interface {
    Get(
        ctx context.Context,
        checkPointID string,
    ) ([]byte, bool, error)

    Set(
        ctx context.Context,
        checkPointID string,
        checkPoint []byte,
    ) error
}
```

По сути, это интерфейс KV-хранилища:

- ключ — идентификатор контрольной точки;
- значение — сериализованные данные выполнения графа.

Eino не требует использования конкретной базы данных. Можно реализовать хранилище на основе Redis, PostgreSQL, файловой системы или другого подходящего механизма.

```mermaid
flowchart LR
    A[Stream / Invoke] -->|interrupt| B[Serialize checkpoint]
    B --> C[(SQLite checkpoints)]
    D[Повторный запрос с thread_id] --> E[Get CheckPointID]
    E --> C
    C --> F[Resume с Human]
```

Для учебного проекта я выбрал SQLite. Она не требует отдельного сервиса и позволяет сохранять данные между перезапусками приложения.

### Реализация на SQLite

```go
type SqliteCheckPoint struct {
    db *sql.DB
}
```

Получение контрольной точки:

```go
func (sc *SqliteCheckPoint) Get(
    ctx context.Context,
    checkPointID string,
) ([]byte, bool, error) {
    var payload []byte

    err := sc.db.QueryRowContext(
        ctx,
        `SELECT payload
         FROM checkpoints
         WHERE id = ?`,
        checkPointID,
    ).Scan(&payload)

    if errors.Is(err, sql.ErrNoRows) {
        return nil, false, nil
    }

    if err != nil {
        return nil, false, err
    }

    return payload, true, nil
}
```

Сохранение выполняется с помощью `INSERT ... ON CONFLICT`:

```go
func (sc *SqliteCheckPoint) Set(
    ctx context.Context,
    checkPointID string,
    checkPoint []byte,
) error {
    _, err := sc.db.ExecContext(ctx, `
        INSERT INTO checkpoints (
            id, payload, updated_at
        )
        VALUES (?, ?, strftime('%s', 'now'))
        ON CONFLICT(id) DO UPDATE SET
            payload = excluded.payload,
            updated_at = excluded.updated_at
    `, checkPointID, checkPoint)

    return err
}
```

Путь к базе данных задаётся параметром `checkpoint_path` или переменной окружения `CHECKPOINT_PATH`.

По умолчанию используется:

```text
data/checkpoints.db
```

В Docker база располагается по пути:

```text
/app/data/checkpoints.db
```

Для сохранения данных после пересоздания контейнера каталог необходимо разместить в подключённом томе.

### Подключение хранилища к графу

Хранилище передаётся при компиляции графа:

```go
r, err := g.Compile(
    ctx,
    compose.WithGraphName("EinoDeer"),
    compose.WithCheckPointStore(
        model.NewDeerCheckPoint(ctx),
    ),
)
```

При вызове графа указывается идентификатор контрольной точки:

```go
_, err = r.Invoke(
    ctx,
    consts.Coordinator,
    compose.WithCheckPointID(req.ThreadID),
)
```

В Deer-Go для этой цели используется `ThreadID` исследовательской сессии.

Например:

```text
thread_id = monitoring-research-001
```

Первоначальный запрос и последующее подтверждение плана должны содержать один и тот же идентификатор.

При этом идентификатор отвечает только за поиск контрольной точки. Содержание нового пользовательского решения необходимо отдельно передать в восстановленное состояние до повторной обработки Human.

### Сериализация пользовательского состояния

Для восстановления пользовательского состояния в Eino регистрируется соответствующий тип:

```go
func init() {
    err := compose.RegisterSerializableType[State](
        "DeerState",
    )
    if err != nil {
        panic(err)
    }
}
```

В проекте также предусмотрена JSON-сериализация состояния.

Если для структуры реализовать собственный `UnmarshalJSON`, внутри него нельзя просто повторно вызвать `json.Unmarshal` с тем же получателем: это приведёт к рекурсивному вызову метода.

Один из стандартных способов решения — использовать новый именованный тип:

```go
func (s *State) UnmarshalJSON(data []byte) error {
    type StateAlias State

    var tmp StateAlias

    if err := json.Unmarshal(data, &tmp); err != nil {
        return err
    }

    *s = State(tmp)
    return nil
}
```

Для обычной структуры без специальной логики преобразования собственные методы JSON-сериализации могут и не понадобиться.

Важно не путать сериализацию `State` с сохранением контрольной точки. Первая описывает представление пользовательских данных, вторая необходима для восстановления самого процесса выполнения графа.

### Как проверить восстановление после перезапуска

Для проверки механизма достаточно следующего сценария:

1. Запустить приложение.
2. Отправить запрос о выборе стека мониторинга.
3. Дождаться формирования плана и события `interrupt`.
4. Сохранить полученный `ThreadID`.
5. Остановить приложение.
6. Запустить его повторно с той же базой SQLite.
7. Отправить подтверждение плана с сохранённым `ThreadID`.

Ожидаемый результат — граф восстановит контрольную точку, повторно выполнит Human и перейдёт к исследованию без повторного формирования уже согласованного плана.

Именно такой сценарий стоит проверять интеграционным тестом.

При этом контрольная точка не гарантирует продолжение работы после аварийного завершения в произвольной строке программы. Восстановление возможно относительно состояния, которое успело сохраниться.

Есть и ещё одна особенность: поскольку прерванный узел выполняется повторно, операции с побочными эффектами внутри него необходимо проектировать с учётом возможного повторного вызова.

## 8. Research Team: как выполняется исследование

После подтверждения плана управление переходит к исследовательской части приложения.

К этому моменту в состоянии уже есть набор задач. Например:

```text
1. Сравнение Prometheus и VictoriaMetrics
2. Интеграция с OpenTelemetry
3. Хранение и масштабирование
4. Эксплуатационные затраты
5. Варианты архитектуры
```

Каждую задачу необходимо передать подходящему исполнителю, собрать материалы и сохранить результат.

### Выбор следующего шага

Фактический Router Research Team (`biz/eino/research_team.go`) ищет первый шаг без `ExecutionRes` и направляет его Researcher или Coder:

```go
func routerResearchTeam(ctx context.Context, input string, opts ...any) (output string, err error) {
    err = compose.ProcessState[*model.State](ctx, func(_ context.Context, state *model.State) error {
        defer func() {
            output = state.Goto
        }()
        state.Goto = consts.Planner
        if state.CurrentPlan == nil {
            return nil
        }
        for i, step := range state.CurrentPlan.Steps {
            if step.ExecutionRes != nil {
                continue
            }
            switch step.StepType {
            case model.Research:
                state.Goto = consts.Researcher
                return nil
            case model.Processing:
                state.Goto = consts.Coder
                return nil
            }
        }
        if state.PlanIterations >= state.MaxPlanIterations {
            state.Goto = consts.Reporter
            return nil
        }
        return nil
    })
    return output, nil
}
```

Алгоритм такой:

1. По умолчанию `Goto = Planner` — если шаги закончились, но лимит итераций ещё не исчерпан, граф вернётся к планированию.
2. Первый шаг с `ExecutionRes == nil` и `step_type: research` уходит в Researcher.
3. Первый незаполненный шаг с `step_type: processing` уходит в Coder.
4. Если незаполненных шагов нет и `PlanIterations >= MaxPlanIterations`, управление передаётся Reporter.

Researcher после работы записывает текст ответа модели в `ExecutionRes` и возвращает управление Research Team (`biz/eino/researcher.go`):

```go
for i, step := range state.CurrentPlan.Steps {
    if step.ExecutionRes == nil {
        str := strings.Clone(last.Content)
        state.CurrentPlan.Steps[i].ExecutionRes = &str
        break
    }
}
state.Goto = consts.ResearchTeam
```

Запись идёт в элемент среза по индексу, а не в копию `step` из `range`. Иначе изменения не попали бы в `CurrentPlan`.

### Как выглядит исследовательский цикл

Рассмотрим второй шаг:

> Изучить интеграцию Prometheus и VictoriaMetrics с OpenTelemetry.

Одного обращения к языковой модели может оказаться недостаточно. Исследовательскому агенту потребуется получить сведения из документации и обработать найденные материалы.

Упрощённо процесс выглядит так:

```text
Получить задачу из Plan
          │
          ▼
Подготовить контекст
          │
          ▼
    Обратиться к LLM ◄──────────┐
          │                     │
          ▼                     │
    Есть ToolCalls?             │
          │                     │
     Да ──┴──► Вызвать инструмент
          │                     │
          │          Передать результат
          │                     │
         Нет                    │
          │
          ▼
Сохранить результат шага
          │
          ▼
Перейти к следующей задаче
```

```mermaid
flowchart TD
    A[Взять шаг с пустым ExecutionRes] --> B[Load контекста]
    B --> C[LLM]
    C -->|ToolCalls| D[MCP web_search / fetch_url]
    D --> C
    C -->|текст без tool| E[Записать ExecutionRes]
    E --> F[Вернуться в Research Team]
```

Например, в рамках этой задачи модель может сформировать поисковые запросы:

```text
Prometheus OTLP metrics ingestion documentation

VictoriaMetrics OpenTelemetry Collector integration

OpenTelemetry Collector Prometheus remote write
```

После выполнения запросов модель получает материалы, анализирует их и формирует сводку по конкретному вопросу.

Здесь важно различать два результата:

1. Ответ внешнего инструмента — например, содержимое найденной страницы.
2. Результат выполнения исследовательского шага — обработанная информация, которую можно передать следующим компонентам.

Если записывать в план весь необработанный поисковый вывод, объём контекста быстро вырастет. Особенно заметной эта проблема становится при использовании небольших локальных моделей.

### Упрощённая реализация выполнения шага

Чтобы отделить детали Eino и MCP от логики исследования, представим исполнителя в виде интерфейса:

```go
type StepExecutor interface {
    Execute(
        ctx context.Context,
        step Step,
    ) (string, error)
}
```

Тогда последовательное выполнение задач можно описать следующим образом:

```go
func executePlan(
    ctx context.Context,
    plan *Plan,
    executor StepExecutor,
) error {
    if plan == nil {
        return errors.New("plan is nil")
    }

    for i := range plan.Steps {
        if err := ctx.Err(); err != nil {
            return err
        }

        step := &plan.Steps[i]

        if hasResult(*step) {
            continue
        }

        result, err := executor.Execute(ctx, *step)
        if err != nil {
            return fmt.Errorf(
                "execute step %q: %w",
                step.Title,
                err,
            )
        }

        if strings.TrimSpace(result) == "" {
            return fmt.Errorf(
                "step %q returned empty result",
                step.Title,
            )
        }

        step.ExecutionRes = &result
    }

    return nil
}
```

В графовой реализации выбор исполнителя и обработка результата распределены между соответствующими узлами. Приведённый пример показывает только работу с планом.

После выполнения первых двух задач состояние исследования будет выглядеть примерно так:

| Задача | Состояние |
|---|---|
| Сравнение Prometheus и VictoriaMetrics | Выполнена |
| Интеграция с OpenTelemetry | Выполнена |
| Хранение и масштабирование | Ожидает выполнения |
| Эксплуатационные затраты | Ожидает выполнения |
| Варианты архитектуры | Ожидает выполнения |

При повторном планировании уже собранные материалы можно использовать как часть контекста.

### Когда необходимо вернуться к Planner

В рассматриваемой архитектуре на дальнейшее выполнение влияют несколько признаков:

- наличие шагов без результата;
- значение `HasEnoughContext`;
- ограничение числа итераций планирования `max_plan_iterations`.

Эти признаки отвечают на разные вопросы.

Пустой `ExecutionRes` означает, что для конкретной задачи ещё не сохранён результат. `HasEnoughContext` отражает оценку достаточности собранного контекста. Лимит итераций ограничивает продолжительность исследовательского цикла.

Например, все шаги могут быть заполнены, но при подготовке сравнительной таблицы выяснится, что для оценки стоимости эксплуатации не хватает сведений о требованиях к дисковому пространству.

В этом случае полезно дополнить план задачей по оценке объёма хранения метрик, а не повторять уже выполненное исследование документации.

Конкретный порядок проверки условий определяется Router соответствующих компонентов.

При проектировании такого цикла важно отдельно определить, что произойдёт после исчерпания лимита итераций. Для исследовательского приложения разумнее подготовить неполный отчёт с указанием недостатка данных, чем продолжать генерацию без ограничений.

## 9. MCP: подключение внешних инструментов

Языковая модель сама по себе не получает доступ к поисковым системам или другим внешним сервисам.

Она может сформировать запрос на использование инструмента, но выполнение этого запроса остаётся задачей приложения.

В Deer-Go для подключения инструментов используется **Model Context Protocol (MCP)**.

MCP определяет общий способ взаимодействия AI-приложений с внешними инструментами и источниками данных.

Клиенты создаются при старте приложения в `biz/infra/mcp.go`. Для каждого сервера из yaml выбирается транспорт stdio или SSE, затем выполняется MCP `initialize`:

```go
func CreateMCPClients() (map[string]client.MCPClient, error) {
    clients := make(map[string]client.MCPClient)

    for name, server := range conf.Config.MCP.Servers {
        transportType := transportStdio
        if strings.TrimSpace(server.URL) != "" {
            transportType = transportSSE
        }

        var mcpClient client.MCPClient
        var err error

        if transportType == transportSSE {
            mcpClient, err = client.NewSSEMCPClient(server.URL, options...)
        } else {
            mcpClient, err = client.NewStdioMCPClient(server.Command, env, server.Args...)
        }
        if err != nil {
            return nil, fmt.Errorf("failed to create MCP client for %s: %w", name, err)
        }

        initRequest := mcp.InitializeRequest{}
        initRequest.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
        initRequest.Params.ClientInfo = mcp.Implementation{
            Name:    "deer-go",
            Version: "0.1.0",
        }
        _, err = mcpClient.Initialize(ctx, initRequest)
        if err != nil {
            return nil, fmt.Errorf("failed to initialize MCP client for %s: %w", name, err)
        }
        clients[name] = mcpClient
    }
    return clients, nil
}
```

Researcher подключает все клиенты как инструменты Eino:

```go
researchTools := []tool.BaseTool{}
for _, cli := range infra.MCPServer {
    ts, err := mcp.GetTools(ctx, &mcp.Config{Cli: cli})
    if err != nil {
        ilog.EventError(ctx, err, "builder_error")
    }
    researchTools = append(researchTools, ts...)
}
```

В docker-конфигурации это два stdio-сервера: `search` (`web_search`, `fetch_url`) и `python` (`execute_python`, …).

### Как взаимодействуют модель и MCP-сервер

```text
┌────────────────────────────┐
│      Research Agent        │
│                            │
│      Контекст + LLM        │
└──────────────┬─────────────┘
               │ ToolCall
               ▼
┌────────────────────────────┐
│     Go-приложение          │
│                            │
│      MCP-клиент            │
└──────────────┬─────────────┘
               │
               ▼
┌────────────────────────────┐
│        MCP-сервер          │
│                            │
│  Поиск / чтение страниц /  │
│  вычисления                │
└────────────────────────────┘
```

```mermaid
flowchart LR
    LLM[LLM / Researcher] -->|ToolCall| App[Go-приложение]
    App -->|tools/call| MCP[MCP-сервер stdio]
    MCP -->|результат| App
    App --> LLM
```

При подключении приложение получает от MCP-сервера список инструментов и их описания. Затем информация о доступных инструментах передаётся языковой модели.

Когда модель формирует `ToolCall`, приложение вызывает соответствующий инструмент и возвращает полученный результат в контекст модели.

Например, запрос на выполнение поиска концептуально может выглядеть так:

```json
{
  "name": "web_search",
  "arguments": {
    "query": "VictoriaMetrics OpenTelemetry Collector integration"
  }
}
```

Название инструмента и набор аргументов зависят от используемого MCP-сервера.

В терминах MCP такой вызов передаётся методом `tools/call`. Обнаружение доступных инструментов выполняется через `tools/list`.

### Как это связано с планом исследования

Вернёмся к структуре `Step`:

```go
type Step struct {
    NeedWebSearch bool
    Title         string
    Description   string
    StepType      StepType
    ExecutionRes  *string
}
```

Поле `NeedWebSearch` указывает, требуется ли для выполнения задачи обращение к внешним источникам.

Исследовательский агент при этом не обязан знать, какая именно поисковая система используется внутри подключённого инструмента.

Например, можно заменить реализацию поискового сервиса или добавить новый источник информации, не изменяя структуру `Plan` и маршрутизацию основного графа.

В проекте также предусмотрен инструмент для выполнения Python-кода. В нашем сценарии он может пригодиться для вычислительных задач: например, при оценке приблизительного объёма данных на основании количества временных рядов, частоты сбора метрик и срока хранения.

Однако результаты таких вычислений зависят от исходных допущений. Поэтому в отчёте важно отделять измеренные характеристики систем от оценок, полученных расчётным способом.

### Ограничения MCP

MCP стандартизирует взаимодействие с инструментами, но не делает результаты их работы автоматически достоверными.

Поисковая выдача может содержать устаревшие сведения, рекламные материалы и противоречащие друг другу данные.

Кроме того, приложение должно определять перечень доступных инструментов, проверять аргументы и ограничивать ресурсы, которые могут использоваться при выполнении внешних действий.

Особого внимания требует выполнение программного кода, сформированного языковой моделью. Для него необходима изолированная среда с ограниченными правами и ресурсами.

## 10. Как Reporter формирует итоговый отчёт

После завершения исследовательской части в `Plan` находятся не только исходные задачи, но и результаты их выполнения.

Теперь необходимо объединить материалы в один документ.

На этом этапе Reporter получает исходную задачу и собранные результаты. В отличие от исследовательского агента, его основная задача — не поиск новой информации, а её структурирование.

Для нашего примера контекст можно подготовить в следующем виде:

```text
Исходная задача:
Подобрать стек наблюдаемости для Go-бэкенда.

Результаты исследования:

1. Сравнение Prometheus и VictoriaMetrics
   [результат первого шага]

2. Интеграция с OpenTelemetry
   [результат второго шага]

3. Хранение и масштабирование
   [результат третьего шага]

4. Эксплуатационные затраты
   [результат четвёртого шага]

Требования к отчёту:
- Сравнить рассмотренные решения.
- Указать ограничения каждого варианта.
- Предложить архитектуру небольшого проекта.
- Предложить архитектуру высоконагруженного проекта.
- Явно отметить недостаток исходных данных.
```

Фактическая подготовка контекста — в `loadReporterMsg` (`biz/eino/reporter.go`). Reporter не склеивает одну большую строку, а собирает набор сообщений: заголовок плана, системные требования к формату отчёта, затем каждое заполненное `ExecutionRes` и исходные `state.Messages`.

```go
if state.CurrentPlan == nil {
    return fmt.Errorf("reporter: current plan is nil")
}
msg := []*schema.Message{}
msg = append(msg,
    schema.UserMessage(fmt.Sprintf(
        "# Research Requirements\n\n## Task\n\n %v \n\n## Description\n\n %v",
        state.CurrentPlan.Title,
        state.CurrentPlan.Thought,
    )),
    schema.SystemMessage("IMPORTANT: Structure your report according to the format in the prompt. ..."),
)
for _, step := range state.CurrentPlan.Steps {
    if step.ExecutionRes == nil {
        continue
    }
    msg = append(msg, schema.UserMessage(fmt.Sprintf(
        "Below are some observations for the research task:\n\n %v",
        *step.ExecutionRes,
    )))
}
if len(state.Messages) > 0 {
    msg = append(msg, state.Messages...)
}
```

Подграф Reporter тот же, что у Planner: `load` → LLM → `router`. Router только пишет `Goto = compose.END`.

Полученный набор сообщений форматируется шаблоном промпта и уходит в модель.

### Проблема размера контекста

Чем больше источников изучает система, тем больше информации необходимо передать Reporter.

Если каждый исследовательский шаг сохраняет несколько страниц документации, итоговый контекст может оказаться слишком большим для используемой модели.

Один из вариантов решения — сохранять структурированные сводки с основными выводами и ссылками на источники вместо полного текста страниц.

Другой вариант — формировать отчёт по частям, обрабатывая отдельные группы задач.

Для нашего исследования итоговый документ должен содержать как минимум:

- сравнительную таблицу систем мониторинга;
- описание интеграции с OpenTelemetry;
- варианты сбора и хранения метрик;
- оценку эксплуатационных затрат с указанием исходных допущений;
- архитектуру небольшого проекта;
- архитектуру высоконагруженного проекта;
- ограничения и ссылки на использованные материалы.

При этом заполненность всех полей `ExecutionRes` не гарантирует достоверность отчёта. Контроль полноты исследования и проверка фактической корректности полученной информации — разные задачи.

## 11. Как передавать ход исследования клиенту через SSE

Исследование может включать несколько обращений к модели и десятки внешних операций.

Если сервер отправит ответ только после завершения всей работы, пользователь не будет понимать, выполняется ли исследование или приложение зависло.

Для передачи промежуточных событий в Deer-Go используется **Server-Sent Events (SSE)**.

SSE работает поверх HTTP и позволяет серверу последовательно отправлять клиенту события по мере их появления.

### Как получить события графа

В Eino предусмотрен механизм callbacks — обработчиков событий выполнения компонентов.

С их помощью можно отслеживать:

- запуск узла;
- завершение его работы;
- возникновение ошибки;
- начало потоковой генерации;
- получение очередной части ответа модели.

В учебном приложении обработчик связывает события Eino с конкретной исследовательской сессией и SSE-соединением.

Структура из `biz/infra/logger.go`:

```go
type LoggerCallback struct {
    callbacks.HandlerBuilder

    ID  string
    SSE *sse.Writer
    Out chan string
}
```

Здесь `ID` связывает обработчик с сессией (`thread_id`), а `SSE` используется для отправки событий клиенту. `Out` нужен консольному режиму.

### Обработка потокового результата

Один из наиболее интересных обработчиков Eino — `OnEndWithStreamOutput`.

Вместо полностью сформированного результата он получает поток, из которого можно последовательно читать отдельные фрагменты.

Фактический `OnEndWithStreamOutput` в `LoggerCallback` читает поток в горутине и закрывает его там же:

```go
func (cb *LoggerCallback) OnEndWithStreamOutput(
    ctx context.Context,
    info *callbacks.RunInfo,
    output *schema.StreamReader[callbacks.CallbackOutput],
) context.Context {
    msgID := util.RandStr(20)
    go func() {
        defer output.Close()
        for {
            frame, err := output.Recv()
            if errors.Is(err, io.EOF) {
                break
            }
            if err != nil {
                return
            }
            switch v := frame.(type) {
            case *schema.Message:
                _ = cb.pushMsg(ctx, msgID, v)
            case *ecmodel.CallbackOutput:
                _ = cb.pushMsg(ctx, msgID, v.Message)
            case []*schema.Message:
                for _, m := range v {
                    _ = cb.pushMsg(ctx, msgID, m)
                }
            }
        }
    }()
    return ctx
}
```

`Close` стоит внутри горутины. Если закрыть поток через `defer` во внешней функции и затем запустить чтение асинхронно, `defer` сработает сразу после `return`, и поток закроется раньше, чем горутина успеет прочитать chunk'и.

`pushMsg` смотрит на `state.Goto` и тип сообщения: tool-role уходит как `tool_call_result`, `ToolCalls` — как `tool_calls` / `tool_call_chunks`, остальное — `message_chunk`.

Также не каждый потоковый результат следует отправлять пользователю как обычный текст.

Если обработка выполняется асинхронно, ответственность за закрытие потока должна оставаться у компонента, который его читает. При этом необходимо учитывать правила владения потоком, установленные callback API используемой версии Eino.

Также не каждый потоковый результат следует отправлять пользователю как обычный текст.

Внутри графа строки могут использоваться для передачи служебных значений, в том числе имён следующих узлов. Обработчик должен различать пользовательские сообщения, результаты инструментов и внутренние события выполнения.

### Формат SSE-событий

В приложении используются разные типы событий.

| Событие | Назначение |
|---|---|
| `message_chunk` | Фрагмент текстового ответа |
| `tool_calls` | Информация о вызове инструментов |
| `interrupt` | Запрос на действие пользователя |

На уровне протокола SSE событие состоит из имени, данных и пустой строки, обозначающей окончание сообщения.

Ниже приведён пример возможного представления событий для нашего сценария.

Фрагмент формируемого плана:

```text
event: message_chunk
data: {"content":"Сравнить Prometheus и VictoriaMetrics"}

```

Запрос на подтверждение:

```text
event: interrupt
data: {"thread_id":"monitoring-research-001","reason":"confirm_plan"}

```

Информация о вызове инструмента:

```text
event: tool_calls
data: {"name":"web_search","query":"Prometheus OTLP integration"}

```

Для отправки подобного события через стандартный `net/http` можно использовать следующий код:

```go
func sendEvent(
    w http.ResponseWriter,
    event string,
    data any,
) error {
    payload, err := json.Marshal(data)
    if err != nil {
        return err
    }

    if _, err := fmt.Fprintf(
        w,
        "event: %s\ndata: %s\n\n",
        event,
        payload,
    ); err != nil {
        return err
    }

    return http.NewResponseController(w).Flush()
}
```

Перед началом передачи событий HTTP-обработчик устанавливает соответствующий тип содержимого:

```go
w.Header().Set("Content-Type", "text/event-stream")
w.Header().Set("Cache-Control", "no-cache")
```

В приведённом примере предполагается, что имена событий определяются приложением, а запись в `ResponseWriter` выполняется последовательно.

Если события поступают одновременно от нескольких компонентов графа, их необходимо упорядочить перед записью в HTTP-ответ.

### Как SSE сочетается с Human-in-the-Loop

SSE — однонаправленный канал. Клиент получает события от сервера, но пользовательские действия передаются отдельными HTTP-запросами.

Для нашего примера взаимодействие можно представить так:

```text
Клиент                                  Сервер
   │                                       │
   │ Запрос на исследование                │
   ├──────────────────────────────────────►│
   │                                       │
   │ message_chunk: формирование плана     │
   │◄──────────────────────────────────────┤
   │                                       │
   │ interrupt: подтвердите план           │
   │◄──────────────────────────────────────┤
   │                                       │
   │ Подтверждение + ThreadID              │
   ├──────────────────────────────────────►│
   │                                       │
   │ tool_calls: поиск информации          │
   │◄──────────────────────────────────────┤
   │                                       │
   │ message_chunk: результаты шагов       │
   │◄──────────────────────────────────────┤
   │                                       │
   │ message_chunk: итоговый отчёт         │
   │◄──────────────────────────────────────┤
```

```mermaid
sequenceDiagram
    participant C as Клиент
    participant S as POST /api/chat/stream
    C->>S: исследование
    S-->>C: message_chunk план
    S-->>C: interrupt
    C->>S: accepted + thread_id
    S-->>C: tool_calls / tool_call_result
    S-->>C: message_chunk отчёт
```

При такой организации серверу необязательно удерживать первоначальное SSE-соединение во время ожидания решения пользователя. После сохранения контрольной точки обработку можно продолжить в рамках следующего HTTP-запроса с тем же `ThreadID`.

Для связи этих этапов используется идентификатор исследования, а не конкретное сетевое соединение.

## 12. Запуск приложения и проверка исследовательского сценария

Для локального запуска потребуется Docker Compose. Стек поднимает `deer-go` на порту `8000`, Ollama и один раз скачивает модель `qwen2.5:3b` (~1.9 ГБ, квантизация Q4_K_M).

Версии из `go.mod` учебного проекта: **Go 1.26**, **Eino v0.9.23**, Hertz v0.10.0, MCP-клиент `mark3labs/mcp-go` v0.54.1, SQLite `modernc.org/sqlite` v1.64.0.

Клонируем репозиторий и поднимаем стек:

```bash
git clone https://github.com/alexdontsov/eino_deer_go_intro.git
cd eino_deer_go_intro
make setup && make up-build
make logs
```

`make setup` копирует `.env.example` → `.env` и при необходимости `conf/deer-go.yaml.example`. `make up-build` собирает образ и стартует Compose. В логах `deer-go` нужно дождаться `HTTP server listening`.

Эквивалент без Make:

```bash
cp .env.example .env
docker compose up --build -d
docker compose logs -f deer-go
```

Если `ollama-init` не дотянул модель:

```bash
make pull-model
# или: docker exec -it $(docker compose ps -q ollama) ollama pull qwen2.5:3b
```

Проверка API:

```bash
make smoke QUERY='Подбери стек мониторинга для Go-бэкенда. Кратко.'
```

Или `POST http://127.0.0.1:8000/api/chat/stream` с JSON-полями `thread_id`, `messages`, `auto_accepted_plan`, `max_plan_iterations`, `max_step_num`. Для HITL: `make hitl-start THREAD_ID=article-1`, затем `make hitl-accept THREAD_ID=article-1`.

Запуск без Docker: Go 1.26+, uv, локальная Ollama; `uv sync` в `biz/mcps/search` и `biz/mcps/python`, затем `./run.sh -s`.

После запуска можно проверить несколько сценариев.

### Сценарий 1. Исследование с подтверждением плана

Отправляем исходный запрос:

> Подбери стек мониторинга и наблюдаемости для Go-бэкенда. Сравни Prometheus и VictoriaMetrics, оцени интеграцию с OpenTelemetry и предложи варианты архитектуры.

Отключаем автоматическое подтверждение.

Ожидаемый маршрут:

```text
Coordinator
    ↓
Planner
    ↓
Human
    ↓
Interrupt
```

После получения плана отправляем `"interrupt_feedback": "accepted"` (`consts.AcceptPlan`) с тем же идентификатором сессии.

Граф должен перейти к выполнению исследовательских задач и подготовке отчёта.

### Сценарий 2. Корректировка плана

На этапе подтверждения вместо `"accepted"` отправляем `"interrupt_feedback": "edit_plan"` (`consts.EditPlan`) с комментарием:

> Добавь сравнение решений для централизованного хранения логов и трассировок. Отдельно рассмотри вариант использования OpenTelemetry Collector.

Ожидаемый маршрут:

```text
Planner
    ↓
Human
    ↓
EditPlan
    ↓
Planner
    ↓
Human
```

Проверяем, что обновлённый план учитывает новые требования, а исходная задача не потерялась.

### Сценарий 3. Восстановление после перезапуска

Останавливаем приложение после получения события `interrupt`, запускаем его повторно и подтверждаем ранее сформированный план.

Этот сценарий проверяет совместную работу `InterruptAndRerun`, `CheckPointStore` и механизма восстановления состояния.

### Сценарий 4. Недостаточно информации

Отдельно стоит проверить поведение приложения в ситуации, когда один из инструментов не вернул полезных данных.

Например, если для оценки эксплуатационных затрат отсутствуют необходимые исходные параметры.

В этом случае важно убедиться, что агент не подменяет отсутствующую информацию выдуманными значениями, а дополнительное исследование ограничено заданным числом итераций.

В прогоне из раздела 14 первый `web_search` как раз вернул `No results found`, а Reporter всё равно собрал отчёт из повторного поиска и обрывка генерации. Это хороший тест на «граф жив / исследование слабо».

## 13. Ограничения реализации

Учебный проект демонстрирует организацию исследовательского процесса, но между таким приложением и системой, которую можно использовать в production, остаётся несколько существенных различий.

### Качество локальной модели

`qwen2.5:3b` позволяет запускать приложение локально без обязательного обращения к облачной LLM.

Однако при выборе модели для агентной системы необходимо оценивать не только качество генерации обычного текста.

Для рассматриваемого сценария важны:

- стабильность структурированного вывода;
- корректность выбора инструментов;
- соблюдение инструкций;
- способность обрабатывать результаты нескольких поисковых запросов;
- работа с большим контекстом;
- качество итогового обобщения.

Наличие графа агентов не компенсирует автоматически ограничения самой модели.

### Контроль продолжительности исследования

Лимита повторного планирования недостаточно, если внутри отдельного шага модель может неограниченно запрашивать новые инструменты.

При дальнейшем развитии проекта имеет смысл ограничить:

- количество шагов в плане;
- число вызовов инструментов на один шаг;
- число повторных обращений к модели;
- размер обрабатываемых данных;
- общее время выполнения исследования.

Для ограничения времени выполнения удобно использовать стандартный механизм `context.Context`.

### Хранение состояния

SQLite хорошо подходит для локальной демонстрации и небольшого приложения с одним экземпляром сервера.

При горизонтальном масштабировании необходимо определить, каким образом разные экземпляры приложения будут получать доступ к контрольным точкам.

Потребуется также решить вопросы:

- конкурентного выполнения запросов с одним `ThreadID`;
- удаления завершённых сессий;
- срока хранения контрольных точек;
- совместимости сериализованных данных после обновления приложения;
- обработки повторного подтверждения плана.

Отдельное хранилище понадобится и для итоговых отчётов, если они должны оставаться доступными после завершения графа.

### Достоверность исследования

Самый важный вопрос — насколько можно доверять сформированному отчёту.

Если исследовательский агент заполнил все шаги плана, это означает только то, что процесс выполнения завершён. Это ещё не подтверждает корректность выводов.

Для более надёжной системы необходимо сохранять происхождение информации, связывать утверждения с источниками и отдельно обрабатывать противоречивые данные.

Например, при сравнении Prometheus и VictoriaMetrics важно различать сведения из официальной документации, результаты независимых измерений и оценки, полученные самой моделью.

Такой механизм требует отдельной логики и не сводится к проверке `HasEnoughContext`.

## 14. Что получилось на практике

Цифры ниже — с одного локального прогона 17 декабря 2026. Запрос — сквозной пример статьи. Команда: `POST /api/chat/stream` с `auto_accepted_plan: true`, `max_plan_iterations: 1`, `max_step_num: 2`, `thread_id=astra-auto-1797513116`. Модель — Ollama `qwen2.5:3b` внутри Docker Compose.

| Параметр | Результат |
|---|---|
| Аппаратная конфигурация | AMD Ryzen 7 5700G, 16 потоков, 31 ГиБ RAM |
| Версия Go | 1.26.0 (`go.mod`) |
| Версия Eino | v0.9.23 |
| Модель | `qwen2.5:3b` |
| Квантизация | Q4_K_M, 3.1B параметров, ~1.9 ГБ |
| Количество шагов исследования | 2 (оба `research`; модель вернула ровно 2 шага) |
| Время до готового плана | ~93 с от старта запроса (`gen_plan_ok` в 13:13:29 UTC) |
| Количество вызовов LLM | отдельно не считалось на стороне Ollama; по графу: Coordinator, Planner, два прохода Researcher, Reporter |
| Количество вызовов MCP | 3× `web_search` (плюс 1 внутренний `handoff_to_planner` Coordinator) |
| Количество повторных планирований | 0 |
| Полное время выполнения | **440.6 с** |
| SSE | 8261 событие: 8254 `message_chunk`, 4 `tool_calls`, 3 `tool_call_result` |
| Ошибки структурированного вывода | JSON плана разобрался с первой попытки (`gen_plan_ok`); отчёт Reporter оборвался по `finish_reason: length` |

Маршрут по логам `agent_hand_off`:

```text
coordinator → planner → human_feedback → research_team
    → researcher → research_team
    → researcher → research_team
    → reporter → end
```

Human при `auto_accepted_plan: true` не ждал пользователя.

### Реальный план Planner

```json
{
  "locale": "ru-RU",
  "has_enough_context": false,
  "thought": "Необходимо выполнить глубокий анализ и сравнение различных решений для мониторинга и наблюдаемости для Go-бэкенда, включая Prometheus, VictoriaMetrics и другие. Также необходимо оценить интеграцию с OpenTelemetry, особенности развёртывания и стоимость эксплуатации. Предложу несколько вариантов архитектур для небольшого и высоконагруженного проекта.",
  "title": "Архитектуры мониторинга и наблюдаемости для Go-бэкенда",
  "steps": [
    {
      "need_web_search": true,
      "title": "Анализ и сравнение решений для мониторинга и наблюдаемости",
      "description": "Исследование и сравнение различных решений для мониторинга и наблюдаемости, включая Prometheus, VictoriaMetrics, Datadog, New Relic и другие. Оценка интеграции с OpenTelemetry и особенности развёртывания.",
      "step_type": "research"
    },
    {
      "need_web_search": true,
      "title": "Архитектуры мониторинга для небольшого и высоконагруженного проекта",
      "description": "Предложение нескольких вариантов архитектур для мониторинга и наблюдаемости для Go-бэкенда, подходящих для небольших и высоконагруженных проектов. Оценка стоимости эксплуатации и интеграции с OpenTelemetry.",
      "step_type": "research"
    }
  ]
}
```

### Поисковые запросы модели

Первый `web_search` (пустой ответ DuckDuckGo):

```text
analysis and comparison of observability monitoring solutions Prometheus VictoriaMetrics Datadog New Relic OpenTelemetry integration deployment
```

Повтор с чуть другой формулировкой уже вернул выдачу (в том числе рекламный сниппет Bing). Второй шаг искал по-русски:

```text
архитектуры мониторинга для Go-бэкенда высоконагруженных проектов
```

### Фрагмент ExecutionRes первого шага

После пустого поиска модель переформулировала query и сохранила в шаг сводку по найденным страницам (сокращено, рекламный URL обрезан):

```text
### Problem Statement

Анализ и сравнение различных решений для мониторинга и наблюдаемости, включая Prometheus, VictoriaMetrics, Datadog, New Relic и другие. Оценка интеграции с OpenTelemetry и особенности развёртывания.

### Research Findings

#### 1. Full-Stack Observability - Smarter Monitoring Starts Here
- **Сайт**: [https://www.bing.com/aclick?...]
```

То есть в `ExecutionRes` попал не конспект документации Prometheus, а то, что вернул поиск и что модель успела пересказать.

### Фрагмент отчёта Reporter

Начало сохранённого `report_end` (отчёт обрезан лимитом токенов):

```text
# Архитектуры мониторинга и наблюдаемости для Go-бэкенда

## Архитектуры мониторинга для высоконагруженных проектов

1. **Мониторинг в высоконагруженных проектах**
   - **Ссылка**: http://meetup.otus.ru/hl-lesson-09-10-2024
   - **Краткое описание**: Программа курса включает разбор СУБД и разработку бэкенда...

### Архитектура 1: Prometheus и VictoriaMetrics
**Преимущества**:
- **Prometheus**: Отлично подходит для мониторинга высоконагруженных систем.
- **VictoriaMetrics**: Отличается быстрым и эффективным индексированием метрик...
```

В потоке SSE тот же текст местами перемешан: chunk'и разных сообщений накладываются, `finish_reason` у Reporter — `length`.

### Что пошло не так

1. Первый MCP-поиск вернул `No results found` на длинном английском query.
2. В выдаче второго поиска оказалась реклама Bing, не документация Prometheus/VictoriaMetrics.
3. Reporter упёрся в лимит генерации и отдал обрезанный, местами битый markdown.
4. Стоимость эксплуатации в найденных источниках модель сама пометила как отсутствующую — и всё равно предложила «архитектуру Prometheus + VictoriaMetrics» без проверяемых цифр.

Граф отработал до `end`. Качество исследования при этом осталось на уровне локальной 3B-модели и DuckDuckGo: маршрут интереснее, чем итоговый отчёт.

## Заключение

На первый взгляд разработка Deep Research сводится к написанию нескольких промптов и подключению поискового инструмента. Однако значительная часть прикладного кода вообще не связана с генерацией текста.

Необходимо хранить план, отслеживать результаты отдельных задач, принимать решения о повторном выполнении, обрабатывать действия пользователя и восстанавливать незавершённые исследования.

В Deer-Go эти обязанности распределены между компонентами графа Eino.

За выбор маршрута отвечают Router-узлы, промежуточные данные хранятся в `State`, а механизм контрольных точек позволяет разделить выполнение одного исследования между несколькими HTTP-запросами.

Для меня наиболее интересная часть этой архитектуры — сочетание `InterruptAndRerun` и `CheckPointStore`. Оно позволяет встроить взаимодействие с пользователем непосредственно в процесс выполнения графа, не создавая отдельного механизма ожидания внутри каждого агента.

При этом графовый подход не обязательно нужен каждому LLM-приложению. Если задача сводится к нескольким последовательным обращениям к модели, обычные функции на Go могут оказаться проще и прозрачнее.

Преимущества Eino становятся заметнее, когда появляются вложенные процессы, условные переходы, повторное планирование и необходимость продолжить работу после прерывания.

Следующим этапом развития такого приложения я бы сделал оценку качества самого исследования: сравнил несколько локальных моделей, измерил количество обращений к инструментам и проверил, насколько сформированные отчёты соответствуют найденным источникам.

Потому что корректно выполнить граф и провести качественное исследование — всё-таки две разные задачи.

Исходный код учебного проекта:

**[github.com/alexdontsov/eino_deer_go_intro](https://github.com/alexdontsov/eino_deer_go_intro)**

### Полезные ссылки

- [Eino — репозиторий фреймворка](https://github.com/cloudwego/eino)
- [DeerFlow](https://github.com/bytedance/deer-flow)
- [Ollama](https://ollama.com/)
- [Model Context Protocol](https://modelcontextprotocol.io/)
- [Qwen2.5 в библиотеке Ollama](https://ollama.com/library/qwen2.5)

---

# Редакторские примечания для автора

*Эта часть не входит в текст публикации.*

Статья теперь имеет более последовательную структуру, но до окончательной публикации я бы добавил практический материал из самого приложения.

## 1. Что осталось получить из репозитория

Чтобы полностью устранить разрыв между объяснением архитектуры и реальной реализацией, необходимы следующие исходники:

| Файл или компонент | Для чего нужен |
|---|---|
| `go.mod` | Указать версии Go, Eino и других библиотек |
| `Makefile` | Добавить проверенные команды запуска |
| `README.md` | Проверить порядок установки и конфигурации |
| Определение `State` | Заменить сокращённую структуру реальной |
| Создание основного графа | Показать инициализацию графа и состояния |
| Router Planner | Объяснить точные условия переходов |
| Router Research Team | Показать реальный алгоритм исследования |
| Реализация MCP-клиента | Добавить полноценный пример подключения инструментов |
| HTTP-обработчик исследования | Показать передачу `InterruptFeedback` |
| Реализация Reporter | Заменить иллюстративный пример реальным кодом |
| SSE Callback | Проверить обработку потоков и формат событий |

Особенно важны Research Team и HTTP-обработчик возобновления графа. Без них некоторые объяснения остаются концептуальными.

## 2. Какие иллюстрации добавить

Я бы оставил существующие диаграммы, предварительно проверив их соответствие новой версии текста, и подготовил ещё несколько.

| № | Иллюстрация | Расположение |
|---|---|---|
| 1 | Общая архитектура Deer-Go | Раздел 2 |
| 2 | Граф с условиями переходов | Раздел 2 |
| 3 | Load → LLM → Router | Раздел 3 |
| 4 | Взаимодействие Router, State.Goto и GraphBranch | Раздел 4 |
| 5 | Sequence diagram Human-in-the-Loop | Раздел 6 |
| 6 | Сохранение и восстановление контрольной точки | Раздел 7 |
| 7 | Цикл выполнения исследовательского шага | Раздел 8 |
| 8 | Взаимодействие Eino, LLM и MCP | Раздел 9 |
| 9 | Поток SSE-событий | Раздел 11 |
| 10 | Реальный интерфейс или результат исследования | Раздел 12 |

Текстовые схемы в новой редакции можно использовать как техническое задание на создание этих иллюстраций.

## 3. Самое важное — добавить результаты эксперимента

Я намеренно не стал придумывать результаты выполнения локальной модели.

Перед заключением рекомендую добавить отдельный раздел **«Что получилось на практике»** со следующими данными:

| Параметр | Результат |
|---|---|
| Аппаратная конфигурация | Заполнить |
| Версия Go | Заполнить |
| Версия Eino | Заполнить |
| Модель | `qwen2.5:3b` |
| Квантизация | Заполнить |
| Количество шагов исследования | Измерить |
| Время формирования плана | Измерить |
| Количество вызовов LLM | Измерить |
| Количество вызовов MCP | Измерить |
| Количество повторных планирований | Измерить |
| Полное время выполнения | Измерить |
| Ошибки структурированного вывода | Измерить |

Также необходимо приложить:

- реальный сформированный план;
- пример поискового запроса модели;
- содержимое хотя бы одного заполненного `ExecutionRes`;
- фрагмент итогового отчёта;
- пример неудачного выполнения, если он был.

**На мой взгляд, именно реальный эксперимент с `qwen2.5:3b` может стать главным достоинством статьи и существенно повысить её ценность для аудитории Хабра.** Сама архитектура уже интересна, но демонстрация того, насколько хорошо она работает на небольшой локальной модели, даст читателю результат, которого он не получит из документации Eino.
