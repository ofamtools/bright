#!/usr/bin/perl
# limit.sh SECONDS CMD...: run CMD, and end it with all that it started when it takes longer. Then
# the status is 124.
use strict;
my $seconds = shift; die "usage: limit.sh SECONDS CMD...\n" unless @ARGV && $seconds =~ /^\d+$/;
my $pid = fork // die "fork: $!";
if (!$pid) { setpgrp; exec @ARGV or do { print STDERR "$ARGV[0]: $!\n"; exit 127 } }
my $end = sub { kill -15, $pid; select undef, undef, undef, 0.5; kill -9, $pid };
$SIG{ALRM} = sub { $end->(); print "It took longer than $seconds seconds: @ARGV\n"; exit 124 };
$SIG{$_} = sub { $end->(); exit 143 } for qw(TERM INT HUP);
alarm $seconds;
waitpid $pid, 0;
exit($? & 127 ? 128 + ($? & 127) : $? >> 8);
