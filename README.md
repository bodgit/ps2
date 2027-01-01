[![GitHub release](https://img.shields.io/github/v/release/bodgit/ps2)](https://github.com/bodgit/ps2/releases)
[![Build Status](https://img.shields.io/github/actions/workflow/status/bodgit/ps2/build.yml?branch=main)](https://github.com/bodgit/ps2/actions?query=workflow%3ABuild)
[![Coverage Status](https://coveralls.io/repos/github/bodgit/ps2/badge.svg?branch=main)](https://coveralls.io/github/bodgit/ps2?branch=main)
[![Go Report Card](https://goreportcard.com/badge/github.com/bodgit/ps2)](https://goreportcard.com/report/github.com/bodgit/ps2)
[![GoDoc](https://godoc.org/github.com/bodgit/ps2?status.svg)](https://godoc.org/github.com/bodgit/ps2)
![GitHub go.mod Go version](https://img.shields.io/github/go-mod/go-version/bodgit/ps2)

ps2
===

A library for reading and writing Sony PlayStation 2 memory card images, with or without ECC bytes.

Each save on a memory card is a directory. `Reader.File` and `Writer.Create` exchange a whole save as a single file in the EMS (`.psu`) format, while `Reader.Open` implements `fs.FS` to access the individual files on the memory card.
