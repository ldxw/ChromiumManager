#!/bin/bash

nohup tint2 -c /defaults/tint2rc > /dev/null 2>&1 &
nohup manager > /dev/null 2>&1 &
nohup /usr/bin/chrome --app=http://127.0.0.1:10101 > /dev/null 2>&1 &
