# Data Science Demo

A sample Pixi environment used in the [Share and Reuse Environments](../../src/content/docs/examples/sharing-environments.md) tutorial.

## What's included

- **pixi.toml** - environment spec with Python, scikit-learn, and Streamlit, plus inline tasks for training and interactive prediction

## Quick start

```bash
pixi run train
```

To version it with Nebi, make a project of it with `nebi project create data-science-demo -d "First version" --from-file ./pixi.toml`.

## Tasks

Run any task with `pixi run <task>`:

| Task    | Description                                      |
|---------|--------------------------------------------------|
| `train` | Train a Decision Tree on Iris and print results  |
| `app`   | Launch a Streamlit app for species prediction    |
